# Build context: 04_Backend (the Go server embeds world, venues and the admin console from
# ../server/src/main/resources). docker build -f go-server/Dockerfile 04_Backend
FROM golang:1.27-alpine AS build
WORKDIR /src/go-server
COPY go-server/go.mod go-server/go.sum ./
RUN go mod download
COPY go-server/ ./
COPY server/src/main/resources/world internal/repo/static/data/world
COPY server/src/main/resources/venues internal/repo/static/data/venues
COPY server/src/main/resources/admin-venues internal/repo/static/data/admin
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/frtank1/eventmap/backend/internal/app.Version=${VERSION}" -o /out/server ./cmd/app

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server
ENV PORT=8080
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/server"]
