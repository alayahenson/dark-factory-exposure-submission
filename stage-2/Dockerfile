FROM golang:1.24-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /exposure .

FROM alpine:3.21
RUN adduser -D -H -u 10001 exposure && mkdir /data && chown exposure:exposure /data
COPY --from=build /exposure /usr/local/bin/exposure
ENV PORT=8080 DATA_DIR=/data
USER 10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/exposure"]
