FROM golang:1.24.3 as builder

WORKDIR /app

COPY proto proto
COPY .env .env

COPY telegram-bot/go.mod telegram-bot/go.sum ./telegram-bot/
COPY telegram-bot/ ./telegram-bot/

RUN cd telegram-bot && \
    go mod download && \
    CGO_ENABLED=0 GOOS=linux go build -o telegram-bot

FROM alpine:latest
WORKDIR /app
COPY --from=builder /app/telegram-bot/telegram-bot .
EXPOSE 50051
CMD ["./telegram-bot"]