FROM node:22-alpine AS web
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY index.html tsconfig.json vite.config.ts ./
COPY src ./src
RUN npm run build

FROM golang:1.24-alpine AS api
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY server ./server
RUN CGO_ENABLED=0 go build -trimpath -o /build/vhodjashie ./server

FROM alpine:3.23
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=api /build/vhodjashie /usr/local/bin/vhodjashie
COPY --from=web /app/dist ./dist
USER 65534:65534
EXPOSE 8766
ENTRYPOINT ["/usr/local/bin/vhodjashie"]
