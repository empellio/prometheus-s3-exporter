package exporter

import (
	"context"
	"crypto/tls"
	"log"
	"net/http"
	"sync"
	"time"

	"prometheus-s3-exporter/pkg/config"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/prometheus/client_golang/prometheus"
)

type Manager struct {
	cfg     config.Config
	clients []*targetClient
	wg      sync.WaitGroup
	ready   bool
	readyMu sync.RWMutex
}

type targetClient struct {
	cfg     config.Target
	client  *minio.Client
	stopCh  chan struct{}
	metrics *metrics
}

// metrics wraps Prometheus metrics for reuse.
type metrics struct {
	bucketSizeBytes         *prometheus.GaugeVec
	bucketObjects           *prometheus.GaugeVec
	bucketOldestObjectUnix  *prometheus.GaugeVec
	bucketNewestObjectUnix  *prometheus.GaugeVec
	bucketStorageClassBytes *prometheus.GaugeVec
	scrapeSuccess           *prometheus.GaugeVec
	scrapeDurationSeconds   *prometheus.HistogramVec
}

func NewManager(cfg config.Config) (*Manager, error) {
	m := &Manager{cfg: cfg}

	// Register metrics (shared vectors)
	mets := &metrics{
		bucketSizeBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "s3",
			Name:      "bucket_size_bytes",
			Help:      "Total size in bytes of all objects in the bucket (filtered by prefixes if configured).",
		}, []string{"target", "endpoint", "region", "bucket"}),
		bucketObjects: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "s3",
			Name:      "bucket_objects_total",
			Help:      "Total number of objects in the bucket (filtered by prefixes if configured).",
		}, []string{"target", "endpoint", "region", "bucket"}),
		bucketOldestObjectUnix: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "s3",
			Name:      "bucket_oldest_object_timestamp",
			Help:      "Unix timestamp of the oldest object observed in the bucket.",
		}, []string{"target", "endpoint", "region", "bucket"}),
		bucketNewestObjectUnix: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "s3",
			Name:      "bucket_newest_object_timestamp",
			Help:      "Unix timestamp of the newest object observed in the bucket.",
		}, []string{"target", "endpoint", "region", "bucket"}),
		bucketStorageClassBytes: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "s3",
			Name:      "bucket_storage_class_size_bytes",
			Help:      "Total size in bytes per storage class within the bucket.",
		}, []string{"target", "endpoint", "region", "bucket", "storage_class"}),
		scrapeSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "s3",
			Name:      "scrape_success",
			Help:      "Scrape success status (1=success, 0=error) per target.",
		}, []string{"target", "endpoint"}),
		scrapeDurationSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "s3",
			Name:      "scrape_duration_seconds",
			Help:      "Time spent scraping a target.",
			Buckets:   prometheus.DefBuckets,
		}, []string{"target", "endpoint"}),
	}

	prometheus.MustRegister(
		mets.bucketSizeBytes,
		mets.bucketObjects,
		mets.bucketOldestObjectUnix,
		mets.bucketNewestObjectUnix,
		mets.bucketStorageClassBytes,
		mets.scrapeSuccess,
		mets.scrapeDurationSeconds,
	)

	for _, t := range cfg.Targets {
		c, err := newTargetClient(t, mets)
		if err != nil {
			return nil, err
		}
		m.clients = append(m.clients, c)
	}
	return m, nil
}

func (m *Manager) Start() {
	for _, c := range m.clients {
		m.wg.Add(1)
		go func(tc *targetClient) {
			defer m.wg.Done()
			tc.run()
		}(c)
	}
	// Mark ready after first iteration completes for all targets once.
	go func() {
		// simple wait: once each target reports one scrape, mark ready
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			allOk := true
			for _, c := range m.clients {
				if !c.hasScrapedOnce() {
					allOk = false
					break
				}
			}
			if allOk {
				m.readyMu.Lock()
				m.ready = true
				m.readyMu.Unlock()
				return
			}
			<-ticker.C
		}
	}()
}

func (m *Manager) Stop() {
	for _, c := range m.clients {
		close(c.stopCh)
	}
	m.wg.Wait()
}

func (m *Manager) Ready() bool {
	m.readyMu.RLock()
	defer m.readyMu.RUnlock()
	return m.ready
}

func newTargetClient(t config.Target, mets *metrics) (*targetClient, error) {
	// Configure TLS if needed
	tr := &http.Transport{}
	if t.InsecureSkipVerify {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // user-controlled
	}
	httpClient := &http.Client{Transport: tr, Timeout: t.Timeout}

	mc, err := minio.New(t.Endpoint, &minio.Options{
		Creds:     credentials.NewStaticV4(t.AccessKey, t.SecretKey, ""),
		Secure:    t.Secure,
		Region:    t.Region,
		Transport: tr,
		BucketLookup: func() minio.BucketLookupType {
			if t.PathStyle {
				return minio.BucketLookupPath
			}
			return minio.BucketLookupAuto
		}(),
	})
	if err != nil {
		return nil, err
	}
	mc.SetAppInfo("prometheus-s3-exporter", "0.1.0")
	mc.SetCustomTransport(tr)
	_ = httpClient // currently unused; minio uses transport directly

	return &targetClient{
		cfg:     t,
		client:  mc,
		stopCh:  make(chan struct{}),
		metrics: mets,
	}, nil
}

func (t *targetClient) hasScrapedOnce() bool {
	// Using presence of scrapeSuccess metric as proxy; not perfect but adequate.
	// Prometheus client doesn't expose a direct read, so we track internally if desired.
	// For simplicity, return true once run() set any metric; we can refine by an internal flag.
	// Implement a quick flag.
	tflagMu.RLock()
	ok := scrapedOnce[t]
	tflagMu.RUnlock()
	return ok
}

var (
	tflagMu     sync.RWMutex
	scrapedOnce = map[*targetClient]bool{}
)

func (t *targetClient) run() {
	// Mark scrape once on first successful iteration
	first := true
	ticker := time.NewTicker(t.cfg.RefreshInterval)
	defer ticker.Stop()

	for {
		start := time.Now()
		err := t.scrapeOnce()
		dur := time.Since(start).Seconds()
		t.metrics.scrapeDurationSeconds.WithLabelValues(t.cfg.Name, t.cfg.Endpoint).Observe(dur)
		if err != nil {
			log.Printf("target %s scrape error: %v", t.cfg.Name, err)
			t.metrics.scrapeSuccess.WithLabelValues(t.cfg.Name, t.cfg.Endpoint).Set(0)
		} else {
			t.metrics.scrapeSuccess.WithLabelValues(t.cfg.Name, t.cfg.Endpoint).Set(1)
			if first {
				tflagMu.Lock()
				scrapedOnce[t] = true
				tflagMu.Unlock()
				first = false
			}
		}

		select {
		case <-t.stopCh:
			return
		case <-ticker.C:
		}
	}
}

func (t *targetClient) scrapeOnce() error {
	ctx, cancel := context.WithTimeout(context.Background(), t.cfg.Timeout)
	defer cancel()

	buckets := t.cfg.Buckets
	if len(buckets) == 0 {
		// discover
		list, err := t.client.ListBuckets(ctx)
		if err != nil {
			return err
		}
		buckets = make([]string, 0, len(list))
		for _, b := range list {
			buckets = append(buckets, b.Name)
		}
	}

	// For each bucket, walk objects
	for _, b := range buckets {
		if err := t.collectBucket(ctx, b); err != nil {
			return err
		}
	}
	return nil
}

func (t *targetClient) prefixAllowed(key string) bool {
	// include/exclude prefixes logic
	inc := t.cfg.IncludePrefixes
	exc := t.cfg.ExcludePrefixes
	if len(inc) > 0 {
		ok := false
		for _, p := range inc {
			if len(p) == 0 || (len(key) >= len(p) && key[:len(p)] == p) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for _, p := range exc {
		if len(p) > 0 && len(key) >= len(p) && key[:len(p)] == p {
			return false
		}
	}
	return true
}

func (t *targetClient) collectBucket(ctx context.Context, bucket string) error {
	// Accumulators
	var (
		totalBytes int64
		totalObjs  int64
		oldestTime time.Time
		newestTime time.Time
		classBytes = map[string]int64{}
	)

	// Iterate objects
	ch := t.client.ListObjects(ctx, bucket, minio.ListObjectsOptions{
		Recursive: true,
		MaxKeys:   t.cfg.ListMaxKeys,
	})
	for obj := range ch {
		if obj.Err != nil {
			return obj.Err
		}
		if !t.prefixAllowed(obj.Key) {
			continue
		}
		totalObjs++
		totalBytes += obj.Size
		if obj.LastModified.IsZero() == false {
			if oldestTime.IsZero() || obj.LastModified.Before(oldestTime) {
				oldestTime = obj.LastModified
			}
			if newestTime.IsZero() || obj.LastModified.After(newestTime) {
				newestTime = obj.LastModified
			}
		}
		sc := obj.StorageClass
		if sc == "" {
			sc = "STANDARD"
		}
		classBytes[sc] += obj.Size
	}

	labels := []string{t.cfg.Name, t.cfg.Endpoint, t.cfg.Region, bucket}
	t.metrics.bucketSizeBytes.WithLabelValues(labels...).Set(float64(totalBytes))
	t.metrics.bucketObjects.WithLabelValues(labels...).Set(float64(totalObjs))
	if !oldestTime.IsZero() {
		t.metrics.bucketOldestObjectUnix.WithLabelValues(labels...).Set(float64(oldestTime.Unix()))
	}
	if !newestTime.IsZero() {
		t.metrics.bucketNewestObjectUnix.WithLabelValues(labels...).Set(float64(newestTime.Unix()))
	}
	// storage classes
	for sc, sz := range classBytes {
		t.metrics.bucketStorageClassBytes.WithLabelValues(t.cfg.Name, t.cfg.Endpoint, t.cfg.Region, bucket, sc).Set(float64(sz))
	}
	return nil
}
