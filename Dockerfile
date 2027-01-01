# Build
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/tgrelay .

# Run
FROM alpine:3.21
RUN adduser -D -H -u 10001 app && mkdir -p /data && chown app:app /data
COPY --from=build /out/tgrelay /usr/local/bin/tgrelay
USER app
WORKDIR /data
# Keep the rules on the mounted volume, not on the throwaway container layer.
ENV CONFIG_PATH=/data/relays.json
ENTRYPOINT ["tgrelay"]
