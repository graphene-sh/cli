# graphene CLI

Graphene CLI for GPU serverless workflows.

## Install

### Homebrew tap

```bash
brew install graphene-sh/tap/graphene
```

### Go install

```bash
go install github.com/graphene-sh/cli/cmd/graphene@latest
```

### Curl installer

```bash
curl -fsSL https://raw.githubusercontent.com/graphene-sh/cli/main/install.sh | sh
```

## Run

```bash
graphene run --project-id <project-id> --request-id <request-id> -- python app.py
```

## Test

```bash
go test ./...
```
