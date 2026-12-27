# vdb-core and the engine come from the sibling checkouts (go.mod) until they
# are released; `make image-local` takes the plugin from one too.
PLUGINS ?= ../vdb-postgres-plugins
ENGINE  ?= ../vdb-postgres-engine
IMAGE   ?= vdb-postgres:dev
LIBS = --build-context core-src=../vdb-core --build-context engine-src=$(ENGINE)

.PHONY: build plugin lint unit test e2e speed image image-local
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
unit:
	go test ./...
test:            # needs PGBIN and PGSRC; about an hour
	./tests/run.sh
e2e:             # needs Docker and an image (make image)
	./tests/e2e.sh $(IMAGE)
speed:           # needs PGBIN, a PostgreSQL built without assertions; about 20 minutes
	./tests/speed.sh
image:           # fetches the plugin at the ref in the Dockerfile
	docker buildx build $(LIBS) --secret id=GIT_AUTH_TOKEN,env=GIT_AUTH_TOKEN --load -t $(IMAGE) .
image-local:     # from the sibling checkouts
	docker buildx build --build-context plugins-src=$(PLUGINS) $(LIBS) --load -t $(IMAGE) .
