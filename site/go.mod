// site/ is the Node project of the guide (fwcheck.larmic.de), not Go code. This file only makes it a
// module of its own, so that ./... of fwcheck (go test, golangci-lint, govulncheck) stops here and
// never walks into site/node_modules, where some npm packages ship .go files.
module github.com/larmic/fwcheck/site

go 1.27.0
