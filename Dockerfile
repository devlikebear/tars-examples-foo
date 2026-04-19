# syntax=docker/dockerfile:1
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tars-examples-foo .

FROM alpine:3.20
RUN adduser -D -H -u 10001 app \
    && apk add --no-cache ca-certificates \
    && mkdir -p /data \
    && chown app:app /data
USER app
WORKDIR /app
COPY --from=build /out/tars-examples-foo /app/tars-examples-foo
ENV DATA_DIR=/data ADDR=:8080
EXPOSE 8080
VOLUME ["/data"]
ENTRYPOINT ["/app/tars-examples-foo"]
