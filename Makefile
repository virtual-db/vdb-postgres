# `make image-local` takes the plugin from the sibling checkout.
PLUGINS ?= ../vdb-postgres-plugins
IMAGE   ?= vdb-postgres:dev

.PHONY: build plugin lint unit test e2e oracle speed image image-local
build:
	CGO_ENABLED=0 go build -trimpath -o bin/vdb-postgres .
	go build -o bin/harness ./tests/harness
	go build -o bin/stress ./stress
	go build -o bin/speed ./speed
plugin:          # needs PGBIN
	$(PLUGINS)/build/plugin.sh
lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
	cd oracle && go vet ./...
unit:
	go test ./...
	cd oracle && go test ./...
test:            # needs PGBIN and PGSRC; about an hour
	./tests/run.sh
e2e:             # needs Docker and an image (make image)
	./tests/e2e.sh $(IMAGE)
oracle:          # needs Docker and an image (make image)
	VDB_IMAGE=$(IMAGE) ./oracle/run.sh -seeds-file seeds.txt -steps 300
speed:           # needs PGBIN, a PostgreSQL built without assertions; about 20 minutes
	./tests/speed.sh
image:           # fetches the plugin at the ref in the Dockerfile
	docker buildx build --secret id=GIT_AUTH_TOKEN,env=GIT_AUTH_TOKEN --load -t $(IMAGE) .
image-local:     # from the sibling checkouts
	docker buildx build --build-context plugins-src=$(PLUGINS) --load -t $(IMAGE) .
