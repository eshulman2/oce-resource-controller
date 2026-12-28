GO ?= go
LOCALBIN ?= $(CURDIR)/bin
CONTROLLER_GEN_VERSION := v0.19.0
CONTROLLER_GEN := $(LOCALBIN)/controller-gen-$(CONTROLLER_GEN_VERSION)

.PHONY: all generate manifests test build vet
all: generate manifests test build

generate: $(CONTROLLER_GEN)
	$(CONTROLLER_GEN) object paths=./api/...

manifests: $(CONTROLLER_GEN)
	$(CONTROLLER_GEN) crd paths=./api/... output:crd:artifacts:config=config/crd/bases

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

build:
	mkdir -p $(LOCALBIN)
	$(GO) build -o $(LOCALBIN)/manager ./cmd

$(CONTROLLER_GEN):
	mkdir -p $(LOCALBIN)
	GOBIN=$(LOCALBIN) $(GO) install sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_GEN_VERSION)
	mv $(LOCALBIN)/controller-gen $@
