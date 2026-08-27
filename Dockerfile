FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/caremesh ./cmd/server && mkdir -p /out/data

FROM gcr.io/distroless/base-debian12:nonroot
WORKDIR /app
COPY --from=build /out/caremesh /app/caremesh
COPY --chown=65532:65532 --from=build /out/data /data
ENV CAREMESH_ADDR=:8080 CAREMESH_DATABASE=/data/caremesh.db
VOLUME ["/data"]
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/caremesh"]
