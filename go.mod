module github.com/graphene-sh/cli

go 1.24.0

require github.com/graphene-sh/graphene/pkg/dockerparse v0.0.0

require golang.org/x/text v0.33.0 // indirect

replace github.com/graphene-sh/graphene/pkg/dockerparse => ./pkg/dockerparse
