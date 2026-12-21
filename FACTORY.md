# FACTORY

## Team
Three Band seats, all GitHub Copilot harness (copilot-sdk transport), model mai-code-2-flash:
- DF Planner C (@alayahenson/df-planner-c) - planning / coordination
- DF Builder C (@alayahenson/df-builder-c) - implementation
- DF Checker C (@alayahenson/df-checker-c) - independent verification

Mandates are in mandates/, one file per seat, frozen before the run and containing no task details.

## Official run
- Fresh Band room: 17ffc498-b2b6-4ae3-b66f-c0d6d8f69312 (created 2026-12-21 22:47:30 +08:00)
- One human dispatch to the planner at 22:48:06 +08:00 naming the Exposure specs; no further human steering, approvals or reruns.
- Fresh result repository; stage specs read only when each stage started; complete current-stage spec pasted into each handoff.
- Room export: room.json (846 messages, exported with band room messages --json, message objects unedited).

## Claimed stage: 2
- Stage 1 committed ec41b98, independently checked by DF Checker C.
- Stage 2 committed c7e749950c1c44447a7b23bcfe35e3ad0fb70a60, independently verified PASS by DF Checker C at 23:13:37 +08:00 (go test -race, go vet, build, live HTTP/dashboard/reset/validation probes, restart persistence, Stage 1 immutability).
- After the Stage 2 PASS the planner seat ended its turn without dispatching Stage 3 (last room message 23:13:49 +08:00; Resume agents resumed 0 agents). Per the no-steering rule no further human message was sent, so Stages 3-4 were not built in this run. This submission therefore claims Stage 2 only.

## Offline run
Each stage is a Go standard-library service with its own Dockerfile and RUN.md, no outbound network and no secrets at run time:

```sh
docker build -t exposure-stage-2 stage-2
docker run --rm --network none -e PORT=8080 exposure-stage-2
```

Container builds could not run inside the Codespace (nested container unshare: operation not permitted for docker/podman/buildah); the checker verified the trimmed Go build and live probes instead, and a GitHub Actions workflow (.github/workflows/offline-check.yml) builds and starts each stage with --network none on a clean runner.
