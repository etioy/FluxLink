.PHONY: test

test: ## run Go unit tests
	go test -race ./internal/...
