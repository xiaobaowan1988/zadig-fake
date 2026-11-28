# docker build -t zadig-operator operator
FROM golang:1.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN GOFLAGS=-mod=mod go mod download
COPY . .
RUN CGO_ENABLED=0 GOFLAGS=-mod=mod go build -o /out/operator ./cmd/operator

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/operator /operator
ENTRYPOINT ["/operator"]
