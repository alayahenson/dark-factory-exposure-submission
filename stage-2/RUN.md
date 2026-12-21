# Exposure Stage 2

From the result repository root, build and start the HTTP service (the container listens on
port 8080 by default):

```sh
cd stage-2
docker build -t exposure-stage-2 .
docker run -e PORT=8080 -p 8080:8080 exposure-stage-2
```

The service stores its durable state under `/data`. Mount a persistent Docker volume
there if the container may be removed and recreated. Without a volume, keep and restart the
same container to retain its data:

```sh
docker volume create exposure-stage-2-data
docker run --rm -e PORT=8080 -p 8080:8080 -v exposure-stage-2-data:/data exposure-stage-2
```
