# mcpkit — task runner
#
# Project automation via just — the single task runner for this repo.
# No manual tag recipe: the release workflow cuts tags from PR labels.
# Local CLI builds stamp main.date alongside version/commit.

set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

project_name      := "mcpkit"
project_owner     := "donaldgifford"
go_package        := "github.com/" + project_owner + "/" + project_name
build_dir         := "build"
bin_dir           := build_dir + "/bin"
coverage_out      := "coverage.out"
allowed_licenses  := "Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause,ISC,MPL-2.0"
goimports_local   := "github.com/" + project_owner
# Binding files whose generated output is committed.
binding_files     := "examples/boop/mcpkit.hcl examples/guardian/mcpkit.hcl internal/gen/shapes/mcpkit.hcl"

# Version info derived from git; falls back to dev when not in a repo or tag-less.
commit_hash := `git rev-parse --short HEAD 2>/dev/null || echo unknown`
version     := `git describe --tags --always --dirty 2>/dev/null || echo dev`
build_date  := `date -u +%Y-%m-%dT%H:%M:%SZ`

# Default: list recipes
_default:
    @just --list --unsorted

# ─── Build ──────────────────────────────────────────────────────────

# Build every package, then the CLI
[group('build')]
build: build-cli

# Compile all packages and build the CLI into build/bin/mcpkit
[group('build')]
build-cli:
    @go build ./...
    @mkdir -p {{ bin_dir }}
    @go build -ldflags "-X main.version={{ version }} -X main.commit={{ commit_hash }} -X main.date={{ build_date }}" \
        -o {{ bin_dir }}/{{ project_name }} ./cmd/{{ project_name }}
    @echo "✓ CLI built"

# Regenerate the committed bindings from their contracts
[group('build')]
generate:
    @for f in {{ binding_files }}; do go run ./cmd/{{ project_name }} generate "$f" || exit 1; done

# Remove build artifacts and the Go build cache
[group('build')]
clean:
    @rm -rf {{ bin_dir }}/
    @rm -f {{ coverage_out }}
    @go clean -cache
    @find . -name "*.test" -delete
    @echo "✓ Cleaned build artifacts"

# ─── Run ────────────────────────────────────────────────────────────

# Build then run the CLI from the local bin: just run validate ...
[group('run')]
run *args: build
    @{{ bin_dir }}/{{ project_name }} {{ args }}

# ─── Test ───────────────────────────────────────────────────────────

# Run all tests with the race detector
[group('test')]
test:
    @go test -v -race ./...

# Run tests for a single package: just test-pkg ./pkg/foo
[group('test')]
test-pkg pkg:
    @go test -v -race {{ pkg }}

# Run tests with a coverage profile written to coverage.out
[group('test')]
test-coverage:
    @go test -v -race -coverprofile={{ coverage_out }} ./...

# Run tests and open the HTML coverage report
[group('test')]
test-report:
    @go test -coverprofile={{ coverage_out }} ./...
    @go tool cover -html={{ coverage_out }}

# ─── Lint & format ─────────────────────────────────────────────────

# Run go vet
[group('lint')]
vet:
    @go vet ./...

# Run golangci-lint
[group('lint')]
lint:
    @golangci-lint run ./...

# Run golangci-lint with --fix
[group('lint')]
lint-fix:
    @golangci-lint run --fix ./...

# Verify the golangci-lint configuration
[group('lint')]
lint-config:
    @golangci-lint config verify

# Lint GitHub Actions workflows
[group('lint')]
lint-actions:
    @actionlint

# Lint markdown, and check prettier formatting outside docs/
[group('lint')]
lint-md:
    @markdownlint-cli2 "**/*.md" "#CHANGELOG.md"
    @prettier --check "**/*.md"

# Format markdown with prettier (docs/ and CHANGELOG.md are ignored)
[group('lint')]
fmt-md:
    @prettier --write "**/*.md"

# Lint YAML
[group('lint')]
lint-yaml:
    @yamllint .

# Validate docz documents (schema regions, TOC, README indexes)
[group('lint')]
docs-validate:
    @docz validate

# Fail on whitespace errors in the working tree diff
[group('lint')]
diff-check:
    @git diff --check

# Check the package dependency rules from ADR-0001
[group('lint')]
deps-check:
    @./scripts/deps-check.sh

# Check that the committed bindings are what the generator writes today
[group('lint')]
generate-check:
    @for f in {{ binding_files }}; do go run ./cmd/{{ project_name }} check "$f" || exit 1; done

# Run the live Keycloak trial against a disposable local container (needs docker)
[group('test')]
keycloak-trial:
    @./scripts/keycloak-trial.sh

# Run the live workload trial against a disposable local SPIRE (needs docker)
[group('test')]
spire-trial:
    @./scripts/spire-trial.sh

# Format code with gofmt + goimports
[group('lint')]
fmt:
    @gofmt -s -w .
    @goimports -w -local {{ goimports_local }} .

# ─── License compliance ─────────────────────────────────────────────

# Check dependency licenses against the allow list
[group('license')]
license-check:
    @go-licenses check ./... --allowed_licenses={{ allowed_licenses }}

# Generate CSV report of all dependency licenses
[group('license')]
license-report:
    @go-licenses report ./... --template=.github/licenses-csv.tpl

# ─── Release ────────────────────────────────────────────────────────
# No manual tag recipe here on purpose: the release train cuts tags
# from the merged PR's semver label. Merge with a major/minor/patch
# label to release; dont-release to skip.

# Validate the goreleaser config
[group('release')]
release-check:
    @goreleaser check

# Snapshot release locally (no publish, no sign)
[group('release')]
release-local:
    @goreleaser release --snapshot --clean --skip=publish

# ─── Composite gates ────────────────────────────────────────────────

# Pre-commit gate: vet + lint + dependency rules + generated bindings + test + whitespace check
[group('gate')]
check: vet lint deps-check generate-check test diff-check
    @echo "✓ Pre-commit checks passed"

# Full CI gate: vet + lint + dependency rules + generated bindings + test + build + license-check + docs
[group('gate')]
ci: vet lint deps-check generate-check test build license-check docs-validate
    @echo "✓ CI pipeline complete"
