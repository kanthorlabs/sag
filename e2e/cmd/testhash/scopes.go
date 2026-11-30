package main

type scope struct {
	name      string
	pathspecs []string
}

var repositoryExcludes = []string{
	":(exclude)docs/",
	":(exclude,glob)*.md",
	":(exclude)LICENSE",
	":(exclude).gitignore",
	":(exclude).github/workflows/release.yml",
	":(exclude).github/workflows/image.yml",
}

var buildOnlyExcludes = []string{
	":(exclude,glob)**/*_test.go",
	":(exclude,glob)**/testdata/**",
}

func codeSpecs(extra ...string) []string {
	specs := append([]string{"."}, repositoryExcludes...)
	return append(specs, extra...)
}

func imageSpecs() []string {
	specs := []string{
		"go.mod",
		"go.sum",
		"cmd/",
		"internal/",
		"deploy/embed.go",
		"deploy/pins",
		"deploy/Containerfile",
		".github/workflows/ci.yml",
		".github/workflows/image.yml",
		"e2e/cmd/testhash/",
	}
	return append(specs, buildOnlyExcludes...)
}

var scopes = []scope{
	{name: "unit", pathspecs: codeSpecs()},
	{name: "build-macos", pathspecs: codeSpecs(buildOnlyExcludes...)},
	{name: "devx-unit", pathspecs: codeSpecs()},
	{name: "e2e", pathspecs: codeSpecs()},
	{name: "image", pathspecs: imageSpecs()},
}
