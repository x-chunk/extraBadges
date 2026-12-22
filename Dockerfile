# syntax=docker/dockerfile:1

FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/orbit ./cmd/orbit
# Pre-create the data dir so a fresh named volume inherits nonroot ownership.
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/orbit /orbit
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV ORBIT_ADDR=:8080 \
    ORBIT_DB=/data/orbit.db
VOLUME /data
EXPOSE 8080
ENTRYPOINT ["/orbit"]
CMD ["serve"]
