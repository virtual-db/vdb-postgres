# The engine comes from the module in go.mod; the plugin from the sibling
# checkout. `make image-local` builds from both sibling checkouts.
PLUGINS ?= ../vdb-postgres-plugins
ENGINE  ?= ../vdb-postgres-engine
IMAGE   ?= vdb-postgres:dev

.PHONY: workspace build plugin lint unit test e2e speed image image-local
workspace:
	printf 'go 1.27.4\n\nuse .\n\nreplace github.com/virtual-db/vdb-postgres-engine => $(ENGINE)\n' > go.work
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
image:           # fetches the plugin and the engine at the refs in the Dockerfile
	docker buildx build --secret id=GIT_AUTH_TOKEN,env=GIT_AUTH_TOKEN --load -t $(IMAGE) .
image-local:     # from the sibling checkouts
	docker buildx build --build-context plugins-src=$(PLUGINS) --build-context engine-src=$(ENGINE) --load -t $(IMAGE) .
