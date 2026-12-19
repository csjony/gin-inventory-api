.PHONY: mongo test run lint

mongo: ## Start a one-node MongoDB replica set for tests
	docker run -d --rm --name inventory-mongo -p 27017:27017 mongo:8 --replSet rs0 --bind_ip_all
	sleep 3
	docker exec inventory-mongo mongosh --quiet --eval 'rs.initiate({_id:"rs0",members:[{_id:0,host:"localhost:27017"}]})'

test:
	go test -race -count=1 ./...

lint:
	gofmt -l . | tee /dev/stderr | (! read)
	go vet ./...

run:
	go run ./cmd/server
