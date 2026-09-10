//go:build integration

package messaging

import (
	"context"
	"crypto/rand"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

func TestJetStreamIntegration(t *testing.T) {
	address := os.Getenv("TEST_NATS_URL")
	if address == "" {
		t.Skip("TEST_NATS_URL is unset; real NATS JetStream was not tested")
	}
	cfg := messagingTestConfig()
	cfg.URLs = []string{address}
	cfg.Token = os.Getenv("TEST_NATS_TOKEN")
	cfg.CredentialsFile = os.Getenv("TEST_NATS_CREDENTIALS_FILE")
	cfg.ConnectTimeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Connect(ctx, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	name := "TEST_" + rand.Text()
	subject := "test." + name + ".events"
	created, deleted := false, false
	t.Cleanup(func() {
		defer c.Close()
		if !created || deleted {
			return
		}
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if err := c.JetStream().DeleteStream(cleanupCtx, name); err != nil {
			t.Error(err)
		}
	})
	// Only this opt-in test provisions its unique stream and consumer.
	stream, err := c.JetStream().CreateStream(ctx, jetstream.StreamConfig{
		Name: name, Subjects: []string{subject}, Storage: jetstream.MemoryStorage,
		MaxMsgs: 4, MaxConsumers: 1, Duplicates: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	created = true
	id := rand.Text()
	first, err := c.Publish(ctx, subject, []byte("event"), id)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Publish(ctx, subject, []byte("event"), id)
	if err != nil {
		t.Fatal(err)
	}
	if first.Duplicate || !second.Duplicate || first.Sequence != second.Sequence {
		t.Fatalf("message ID was not deduplicated: first=%+v second=%+v", first, second)
	}
	consumer, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable: "reader", AckPolicy: jetstream.AckExplicitPolicy,
		AckWait: time.Second, MaxAckPending: 1, MaxDeliver: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	received := 0
	for msg := range batch.Messages() {
		received++
		if string(msg.Data()) != "event" || msg.Headers().Get(jetstream.MsgIDHeader) != id {
			t.Fatal("consumer received a different message")
		}
		if err := msg.DoubleAck(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if batch.Error() != nil || received != 1 {
		t.Fatalf("received=%d err=%v", received, batch.Error())
	}
	if err := c.JetStream().DeleteStream(ctx, name); err != nil {
		t.Fatal(err)
	}
	deleted = true
	if err := c.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if !c.JetStream().Conn().IsClosed() {
		t.Fatal("drain returned before the connection closed")
	}
}
