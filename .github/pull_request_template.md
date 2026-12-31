## Summary

<!-- What does this PR change and why? Link related issues (e.g. Closes #123). -->

## Changes

<!-- Bullet list of the main changes. -->

## Testing

<!-- How did you verify this? Paste commands run or describe manual steps. -->

- [ ] `gofmt -l ./cmd ./internal` is empty
- [ ] `go vet ./...`
- [ ] `go test -race -count=1 ./...`
- [ ] `cd web && npm run lint && npm test && npm run build` (if frontend changed)
- [ ] Docs updated (README / `docs/` / CHANGELOG) if behavior changed

## Checklist

- [ ] No API keys, secrets, database files, or private research data are included
- [ ] New dependencies are permissively licensed and `THIRD_PARTY_NOTICES.md` is updated if needed
- [ ] Security-relevant changes are described in the PR (do not disclose vulnerabilities publicly — see `SECURITY.md`)
