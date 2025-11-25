# Builder stage
FROM golang:1.25.4-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -o main ./src/main.go

# Final stage
FROM alpine:3.19

WORKDIR /app
COPY --from=builder /app/main .
COPY --from=builder /app/src/infrastructure/migrations /app/migrations

# Expose port
EXPOSE 8080

CMD ["./main"]