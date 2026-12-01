.PHONY: test race fmt vet

test:
	go test ./...

race:
	go test -race ./...

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './.git/*')

vet:
	go vet ./...
