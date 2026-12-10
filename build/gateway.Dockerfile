FROM golang:1.22 AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download || true
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /out/inferlet-gateway ./cmd/gateway

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/inferlet-gateway /inferlet-gateway
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/inferlet-gateway"]
