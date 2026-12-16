FROM golang:1.19 as builder
ENV GO111MODULE=on
WORKDIR /app

COPY go.mod .
COPY go.sum .
RUN go mod download

# The stage is the same in the Dockerfiles of all the services, so compose runs it only once.
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -p 1 -o bin/ ./cmd/auth ./cmd/cookiechecker ./cmd/core ./cmd/game


FROM alpine:3.18
ENV COLORS_SERVICE_USE_MODE=IN_DOCKER_NET
ENV COLORS_CONFIG_PATH="/root/colors-cookie-service"

RUN apk --no-cache add ca-certificates
WORKDIR /root/
COPY --from=builder /app/bin/cookiechecker ./colors-cookie-service/main
COPY --from=builder /app/config.json ./colors-cookie-service/config.json
EXPOSE 50243
ENTRYPOINT ["/root/colors-cookie-service/main"]
