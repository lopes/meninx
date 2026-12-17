## Summary

<!-- Briefly describe what changed and why. -->

## Verification

- [ ] Added or updated unit/integration tests using strictly synthetic fixtures (`example.com`, RFC 5737)
- [ ] `go vet ./...` passes with 0 issues
- [ ] `go test -race -count=1 ./...` passes with 0 failures
- [ ] `CGO_ENABLED=0 go build ./cmd/meninx` succeeds
- [ ] Minimalist dependency budget respected (no unapproved Go modules added)
- [ ] Commits follow [Scoped Commits](https://scopedcommits.com/) (`<scope>: <description>`) and are cryptographically signed
