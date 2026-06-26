FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/metrofind ./cmd/server

FROM alpine:3.20
RUN adduser -D -H -u 10001 appuser
WORKDIR /app
COPY --from=build /out/metrofind /app/metrofind
COPY --from=build /src/web /app/web
USER appuser
EXPOSE 8080
ENV PORT=8080
ENV STATIC_DIR=/app/web/static
CMD ["/app/metrofind"]
