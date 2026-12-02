## Summary

<!-- Concisely explain WHAT changed and WHY. -->
-

## Linked Issue

<!-- Use `Closes #<id>` or `Refs #<id>` if applicable. -->
- Closes #

## Type of Change

- [ ] Feature (`feat`)
- [ ] Bug fix (`fix`)
- [ ] Documentation (`docs`)
- [ ] Security hardening (`sec`)
- [ ] CI / Packaging / Chores (`ci` / `chore`)

## Verification

- [ ] `go vet ./...` passes locally
- [ ] `go test ./...` passes locally (`go test -race ./...` where supported)
- [ ] Documentation updated if CLI flags, keybindings, or behavior changed

```text
# Paste brief verification results here (never paste secrets or private tokens)
```

## Security & Hygiene Checklist

- [ ] **No secrets or PII:** Zero API keys, PATs, private keys, tokens, or personal emails included (tests use synthetic temp fixtures only).
- [ ] **Command & path safety:** Any Git invocations use explicit argument slices (`exec.CommandContext`, never `sh -c`) with proper `--` and path-boundary checks.
- [ ] **Apache-2.0 compatibility:** Changes comply with [LICENSE](../LICENSE) and [NOTICE](../NOTICE).
