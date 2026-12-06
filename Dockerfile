# Build stage: compile the API server and the Kafka worker
FROM golang:1.26-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go mod tidy
RUN CGO_ENABLED=0 go build -o /bin/server ./cmd/server
RUN CGO_ENABLED=0 go build -o /bin/worker ./cmd/worker

# Run stage: small image with only the two binaries
FROM alpine:3.20
COPY --from=build /bin/server /bin/worker /app/
EXPOSE 8080
CMD ["/app/server"]
