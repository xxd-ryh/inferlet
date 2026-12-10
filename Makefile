# inferlet — build & dev tasks
IMAGE_REGISTRY ?= ghcr.io/xxd-ryh
VERSION ?= v0.1.0
GO ?= go
KIND_CLUSTER ?= inferlet-demo

## Build binaries
.PHONY: build
build: build-operator build-gateway build-mockengine

build-operator:
	$(GO) build -o bin/inferlet-operator ./cmd/operator

build-gateway:
	$(GO) build -o bin/inferlet-gateway ./cmd/gateway

build-mockengine:
	$(GO) build -o bin/inferlet-mockengine ./cmd/mockengine

## Test
.PHONY: test
test:
	$(GO) test ./... -race -count=1

## Lint
.PHONY: lint
lint:
	golangci-lint run

## Docker images
.PHONY: images
images: image-operator image-gateway image-mockengine

image-operator:
	docker build -f build/operator.Dockerfile -t $(IMAGE_REGISTRY)/inferlet-operator:$(VERSION) .

image-gateway:
	docker build -f build/gateway.Dockerfile -t $(IMAGE_REGISTRY)/inferlet-gateway:$(VERSION) .

image-mockengine:
	docker build -f build/mockengine.Dockerfile -t $(IMAGE_REGISTRY)/inferlet-mockengine:$(VERSION) .

## Local demo (kind, ~5 min, no GPU required)
.PHONY: demo
demo: images
	bash demo/kind-quickstart.sh $(KIND_CLUSTER)

.PHONY: demo-clean
demo-clean:
	kind delete cluster --name $(KIND_CLUSTER) || true

## Deploy CRDs into current cluster (dev loop)
.PHONY: install
install:
	kubectl apply -f config/crd/inferenceservice.yaml
	kubectl apply -f config/rbac/rbac.yaml

## Generate manifests from Go markers (requires controller-gen)
.PHONY: manifests
manifests:
	controller-gen object paths=./api/...
