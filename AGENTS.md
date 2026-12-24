# MyDouyin

Go desktop + Android TV client (`internal/core`, `tv/android`).

## Testing & Verification

- **Iterating / subagent tasks**: run targeted package & `-run` tests first (e.g. `go test -short ./internal/<pkg> -run ...`), verify `internal/app` compiles (`go test -c ./internal/app -o /dev/null`), and run `GOOS=windows GOARCH=amd64 go vet` on touched packages.
- **Before merging / when touching shared `internal/app` code**: run `go test -short . ./internal/...`.
- **Android (`tv/android`)**: only run when Android files changed; prefer targeted `./gradlew :app:testDebugUnitTest --tests '*TargetTest*'` and avoid `--stop` so the Gradle daemon stays warm (local default `testParallelForks` is `2`; override with `-PtestParallelForks=N` if needed).
- **iOS**: only run when iOS files changed; prefer `-only-testing` for targeted checks.
