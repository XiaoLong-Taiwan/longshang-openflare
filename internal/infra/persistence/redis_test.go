// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"testing"
	"time"

	"github.com/Rain-kl/OpenFlare/internal/infra/config"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
)

func TestRedisMaintNotificationsConfig(t *testing.T) {
	for _, test := range []struct {
		name    string
		enabled bool
		want    maintnotifications.Mode
	}{
		{name: "disabled by default", enabled: false, want: maintnotifications.ModeDisabled},
		{name: "auto when enabled", enabled: true, want: maintnotifications.ModeAuto},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := redisMaintNotificationsConfig(test.enabled)
			if cfg.Mode != test.want {
				t.Fatalf("maintenance notifications mode = %v, want %v", cfg.Mode, test.want)
			}
		})
	}
}

func TestRedisTracingOmitsCommandStatements(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	spanRecorder := tracetest.NewSpanRecorder()
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder))
	t.Cleanup(func() { require.NoError(t, tracerProvider.Shutdown(context.Background())) })
	require.NoError(t, redisotel.InstrumentTracing(client, redisotel.WithTracerProvider(tracerProvider), redisotel.WithDBStatement(false)))

	ctx := context.Background()
	require.NoError(t, client.Set(ctx, "trace-secret-key", "trace-secret-value", time.Minute).Err())
	_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Set(ctx, "trace-pipeline-secret-key", "trace-pipeline-secret-value", time.Minute)
		return nil
	})
	require.NoError(t, err)

	spans := spanRecorder.Ended()
	require.NotEmpty(t, spans)
	for _, span := range spans {
		for _, attr := range span.Attributes() {
			require.NotEqual(t, semconv.DBStatementKey, attr.Key, "Redis command statement must not be recorded")
			require.NotContains(t, attr.Value.Emit(), "trace-secret-")
		}
	}
}

func TestRedisJSONAndHashHelpers(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	prevRedis := Redis
	prevPrefix := config.Config.Redis.KeyPrefix
	Redis = client
	config.Config.Redis.KeyPrefix = "test:"
	t.Cleanup(func() {
		Redis = prevRedis
		config.Config.Redis.KeyPrefix = prevPrefix
	})

	require.Equal(t, "test:session:1", PrefixedKey("session:1"))

	type sample struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	ctx := context.Background()

	require.NoError(t, SetJSON(ctx, "item", sample{Name: "alpha", Count: 3}, time.Minute))
	var got sample
	require.NoError(t, GetJSON(ctx, "item", &got))
	require.Equal(t, sample{Name: "alpha", Count: 3}, got)

	require.NoError(t, HSetJSON(ctx, "cfg", "k1", sample{Name: "beta", Count: 7}))
	var gotField sample
	require.NoError(t, HGetJSON(ctx, "cfg", "k1", &gotField))
	require.Equal(t, sample{Name: "beta", Count: 7}, gotField)

	require.NoError(t, HDel(ctx, "cfg", "k1"))
	require.ErrorIs(t, HGetJSON(ctx, "cfg", "k1", &gotField), redis.Nil)
}
