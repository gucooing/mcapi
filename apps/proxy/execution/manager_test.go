package execution_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gucooing/gateapi/apps/proxy/execution"
	"github.com/gucooing/gateapi/pkg/identity"
)

func TestBeginUsesIndependentDeadlineAndPreservesIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager, err := execution.NewManager(10 * time.Second)
		if err != nil {
			t.Fatal(err)
		}
		parent, cancel := context.WithTimeout(identity.WithSubject(t.Context(), identity.Subject{
			SubjectType: identity.TypeAPIKey, ID: "verified-user", KeyID: "key", RequestID: "connection-id",
		}), time.Second)
		defer cancel()
		first, completeFirst, err := manager.Begin(parent)
		if err != nil {
			t.Fatal(err)
		}
		defer completeFirst()
		firstDeadline, _ := first.Deadline()
		if firstDeadline != time.Now().Add(10*time.Second) {
			t.Fatal("execution inherited client deadline")
		}
		subject, ok := identity.FromContext(first)
		if !ok || subject.ID != "verified-user" || subject.KeyID != "key" {
			t.Fatal("lost verified identity")
		}
		if subject.RequestID != identity.RequestID(first) || subject.RequestID == "connection-id" {
			t.Fatal("execution must receive its own request ID")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if parent.Err() == nil || first.Err() != nil {
			t.Fatal("client expiry canceled accepted execution")
		}
		second, completeSecond, err := manager.Begin(parent)
		if err != nil {
			t.Fatal(err)
		}
		defer completeSecond()
		if identity.RequestID(first) == identity.RequestID(second) {
			t.Fatal("calls shared a request ID")
		}
		secondDeadline, _ := second.Deadline()
		if !secondDeadline.Equal(firstDeadline.Add(2 * time.Second)) {
			t.Fatal("calls shared a deadline")
		}
		drained := manager.Stop()
		time.Sleep(8 * time.Second)
		synctest.Wait()
		if !errors.Is(first.Err(), context.DeadlineExceeded) || second.Err() != nil {
			t.Fatal("deadlines did not expire independently")
		}
		completeFirst()
		select {
		case <-drained:
			t.Fatal("stopped before second execution finished")
		default:
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !errors.Is(second.Err(), context.DeadlineExceeded) {
			t.Fatal("second deadline did not cancel execution")
		}
		select {
		case <-drained:
			t.Fatal("deadline was mistaken for completed cleanup")
		default:
		}
		completeSecond()
		<-drained
	})
}

func TestStopRejectsCallsAndWaitsForConcurrentCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		manager, err := execution.NewManager(time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		ctx, complete, err := manager.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer complete()
		originalDeadline, _ := ctx.Deadline()
		drained := manager.Stop()
		if manager.Stop() != drained {
			t.Fatal("Stop is not idempotent")
		}
		if _, _, err := manager.Begin(t.Context()); !errors.Is(err, execution.ErrStopping) {
			t.Fatalf("Begin after Stop: %v", err)
		}
		if ctx.Err() != nil {
			t.Fatal("Stop canceled old execution")
		}
		deadline, _ := ctx.Deadline()
		if !deadline.Equal(originalDeadline) {
			t.Fatal("Stop reset deadline")
		}
		select {
		case <-drained:
			t.Fatal("Stop did not wait")
		default:
		}
		var group sync.WaitGroup
		for range 16 {
			group.Go(complete)
		}
		group.Go(func() { <-manager.Stop() })
		group.Wait()
		<-drained
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal("completion did not release context")
		}
	})
}

func TestBeginRacingStop(t *testing.T) {
	manager, err := execution.NewManager(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var group sync.WaitGroup
	for range 32 {
		group.Go(func() {
			<-start
			_, complete, err := manager.Begin(t.Context())
			if err == nil {
				complete()
				return
			}
			if !errors.Is(err, execution.ErrStopping) {
				t.Errorf("Begin: %v", err)
			}
		})
	}
	group.Go(func() { <-start; <-manager.Stop() })
	close(start)
	group.Wait()
	if _, _, err := manager.Begin(t.Context()); !errors.Is(err, execution.ErrStopping) {
		t.Fatalf("Begin after stop: %v", err)
	}
}
