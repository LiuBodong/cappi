package agent

import (
	"context"
	"testing"
	"time"

	"github.com/LiuBodong/cappi/internal/ai"
	"github.com/LiuBodong/cappi/internal/tools"
)

type blockingProvider struct {
	started chan struct{}
	release chan struct{}
	reply   ai.Message
}

func (p *blockingProvider) Chat(ctx context.Context, req ai.Request, onDelta func(ai.Delta)) (ai.Message, error) {
	close(p.started)
	<-p.release
	return p.reply, nil
}

func TestEmitSnapshotIsolatedPerRun(t *testing.T) {
	provider := &blockingProvider{
		started: make(chan struct{}),
		release: make(chan struct{}),
		reply:   assistantText("done"),
	}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 2)

	oldEvents := make(chan Event, 32)
	newEvents := make(chan Event, 32)
	ag.SetEmit(func(event Event) { oldEvents <- event })

	done := make(chan error, 1)
	go func() {
		_, err := ag.Run(context.Background(), "hi")
		done <- err
	}()
	<-provider.started
	ag.SetEmit(func(event Event) { newEvents <- event })
	close(provider.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	sawStart, sawEnd := false, false
	for len(oldEvents) > 0 {
		switch (<-oldEvents).(type) {
		case AgentStart:
			sawStart = true
		case AgentEnd:
			sawEnd = true
		}
	}
	if !sawStart || !sawEnd {
		t.Fatalf("old emitter missed lifecycle events: start=%v end=%v", sawStart, sawEnd)
	}
	if len(newEvents) != 0 {
		t.Fatalf("old run emitted into new emitter: %d events", len(newEvents))
	}
}

func TestSetModelWaitsForRunningTurn(t *testing.T) {
	provider := &blockingProvider{
		started: make(chan struct{}),
		release: make(chan struct{}),
		reply:   assistantText("done"),
	}
	ag := New(provider, tools.NewRegistry(), "sys", 100, 2)

	runDone := make(chan error, 1)
	go func() {
		_, err := ag.Run(context.Background(), "hi")
		runDone <- err
	}()
	<-provider.started

	modelDone := make(chan struct{})
	go func() {
		ag.ApplyModel(provider, ModelConfig{
			Provider:       "p",
			ID:             "m2",
			MaxTokens:      100,
			ContextWindow:  1000,
			ThinkingLevels: rawLevels(map[string]string{"low": "low"}),
		}, "low")
		close(modelDone)
	}()
	select {
	case <-modelDone:
		t.Fatal("model mutation should wait for the active turn")
	case <-time.After(20 * time.Millisecond):
	}
	close(provider.release)
	if err := <-runDone; err != nil {
		t.Fatal(err)
	}
	select {
	case <-modelDone:
	case <-time.After(time.Second):
		t.Fatal("model mutation did not finish after turn")
	}
}
