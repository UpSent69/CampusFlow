FROM node:22-alpine AS frontend
WORKDIR /app
COPY frontend/campusflow/package.json frontend/campusflow/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/campusflow/ ./
ARG VITE_VK_BOT_URL
ENV VITE_VK_BOT_URL=$VITE_VK_BOT_URL
RUN npm run build:integration

FROM golang:1.23-alpine AS backend
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate

FROM alpine:3.22
RUN apk add --no-cache ca-certificates \
    && addgroup -S campus && adduser -S -G campus campus
WORKDIR /app
COPY --from=backend /out/ /app/
COPY --from=backend /src/migrations/ /app/migrations/
COPY --from=frontend /app/dist-integration/ /app/frontend/
ENV APP_ENV=production BACKEND_HOST=0.0.0.0 FRONTEND_DIR=/app/frontend MIGRATIONS_DIR=/app/migrations DB_SSLMODE=require
USER campus:campus
EXPOSE 10000
CMD ["sh", "-c", "export BACKEND_PORT=${PORT:-10000}; /app/migrate -direction up && exec /app/api"]
