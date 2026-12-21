# Dark Factory — Exposure

Submission for the Dark Factory Hackathon (Starfield Labs x BAND), Exposure track, by alayahenson.

## Layout
- `stage-1/` … `stage-4/` — one self-contained service per stage (Dockerfile, RUN.md, source).
- `mandates/` — the frozen mandate for each seat, one file per seat.
- `FACTORY.md` — how the factory was built and run.
- `room.json` — unedited export of the official Band room.
- `usage.json` — wall-clock and usage record.

## Run a stage
See each stage's `RUN.md`. In short:

```sh
docker build -t exposure-stage-1 stage-1
docker run --rm --network none -e PORT=8080 exposure-stage-1
```

The service needs no outbound network and no secrets at run time.

## Presentation
- PDF: presentation/dark-factory-exposure.pdf
- Demo video (95s, with room-record slides and narration): presentation/dark-factory-exposure.mp4
- Offline container check: GitHub Actions workflow offline-check (builds and starts stage-1 and stage-2 with --network none).
