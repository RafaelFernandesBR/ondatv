# syntax=docker/dockerfile:1
FROM golang:1.23-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ondatv ./cmd/ondatv

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/ondatv /ondatv
ENV IPTV_DATA_DIR=/data
EXPOSE 8088
USER 1000:1000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/ondatv", "-healthcheck"]
ENTRYPOINT ["/ondatv"]
