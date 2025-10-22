# Simple Makefile for prometheus-s3-exporter

SHELL := /bin/bash
.DEFAULT_GOAL := build

NAME ?= prometheus-s3-exporter
BIN  ?= bin/$(NAME)

# Version metadata
GIT_DESCRIBE := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_COMMIT   := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE   := $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
VERSION ?= $(GIT_DESCRIBE)
COMMIT  ?= $(GIT_COMMIT)
DATE    ?= $(BUILD_DATE)

LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

# Container registry coordinates
PLATFORMS ?= linux/amd64,linux/arm64

# GHCR: set via CI (e.g., GITHUB_REPOSITORY=owner/repo). Locally, override GHCR_IMAGE.
GHCR_IMAGE ?= ghcr.io/$(shell echo $${GITHUB_REPOSITORY:-owner/repo} | tr '[:upper:]' '[:lower:]')

# Docker Hub: requires DOCKERHUB_USERNAME to be set.
DOCKERHUB_IMAGE ?= $(DOCKERHUB_USERNAME)/$(NAME)

TAG ?= $(VERSION)

.PHONY: build
build: ## Build local binary
	@mkdir -p bin
	GO111MODULE=on CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) .
	@echo "Built $(BIN) (version=$(VERSION) commit=$(COMMIT))"

.PHONY: run
run: build ## Run exporter locally
	./$(BIN) -config config.toml

.PHONY: docker.build
docker.build: ## Build single-arch docker image (uses local arch)
	docker build \
	  --build-arg VERSION=$(VERSION) \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg DATE=$(DATE) \
	  --build-arg REPO=$(GHCR_IMAGE) \
	  -t $(NAME):$(TAG) .
	@echo "Built image $(NAME):$(TAG)"

.PHONY: docker.buildx
docker.buildx: ## Multi-arch build with buildx (push=false)
	docker buildx build \
	  --platform $(PLATFORMS) \
	  --build-arg VERSION=$(VERSION) \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg DATE=$(DATE) \
	  --build-arg REPO=$(GHCR_IMAGE) \
	  -t $(GHCR_IMAGE):$(TAG) .

.PHONY: docker.push.ghcr
docker.push.ghcr: ## Buildx build and push to GHCR (requires auth)
	docker buildx build \
	  --platform $(PLATFORMS) \
	  --push \
	  --build-arg VERSION=$(VERSION) \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg DATE=$(DATE) \
	  --build-arg REPO=$(GHCR_IMAGE) \
	  -t $(GHCR_IMAGE):$(TAG) \
	  -t $(GHCR_IMAGE):latest .

.PHONY: docker.push.dh
docker.push.dh: ## Buildx build and push to Docker Hub (requires DOCKERHUB_USERNAME + login)
	@if [ -z "$(DOCKERHUB_USERNAME)" ]; then echo "DOCKERHUB_USERNAME not set"; exit 1; fi
	docker buildx build \
	  --platform $(PLATFORMS) \
	  --push \
	  --build-arg VERSION=$(VERSION) \
	  --build-arg COMMIT=$(COMMIT) \
	  --build-arg DATE=$(DATE) \
	  --build-arg REPO=$(DOCKERHUB_IMAGE) \
	  -t $(DOCKERHUB_IMAGE):$(TAG) \
	  -t $(DOCKERHUB_IMAGE):latest .

.PHONY: release-images
release-images: docker.push.ghcr docker.push.dh ## Push to both GHCR and Docker Hub

.PHONY: tidy
tidy: ## go mod tidy
	go mod tidy

.PHONY: clean
clean: ## Remove binaries
	rm -rf bin

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z0-9_\.\-]+:.*?## ' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS := ":.*?## "}; {printf "\033[36m%-22s\033[0m %s\n", $$1, $$2}'

