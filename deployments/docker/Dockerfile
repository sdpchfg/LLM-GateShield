FROM golang:1.22-alpine AS builder

ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}

WORKDIR /src
COPY go.mod ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/gateshield ./cmd/gateshield

FROM alpine:3.20

RUN apk add --no-cache ca-certificates && \
    addgroup -S gateshield && \
    adduser -S -G gateshield gateshield

WORKDIR /app
COPY --from=builder /out/gateshield /app/gateshield
COPY configs/config.example.yaml /app/config.yaml

ENV GATESHIELD_CONFIG=/app/config.yaml
EXPOSE 8080

USER gateshield
ENTRYPOINT ["/app/gateshield"]
