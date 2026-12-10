# ghcr.io/xxd-ryh/inferlet-operator
FROM golang:1.22 AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download || true
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/inferlet-operator ./cmd/operator

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/inferlet-operator /inferlet-operator
USER nonroot:nonroot
ENTRYPOINT ["/inferlet-operator"]
