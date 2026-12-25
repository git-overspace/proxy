package selector_test

import (
	"errors"
	"maps"
	"testing"

	"git.overspace/proxy/selective/rules"
	"git.overspace/proxy/selective/selector"
)

func TestSelectorRejectsEntireInvalidBatch(t *testing.T) {
	initial := map[string]string{"one.test": "DIRECT"}
	s := newSelector(t, initial)
	err := s.SetRules(t.Context(), []rules.Entry{
		{Key: "one.test", Value: "RESET"},
		{Key: "WWW.ONE.TEST.", Value: "DIRECT"},
		{Key: "two.test", Value: "UNKNOWN"},
	})
	var batchErr *rules.BatchError
	if !errors.As(err, &batchErr) {
		t.Fatalf("SetRules() = %v, want BatchError", err)
	}
	if issues := batchErr.Issues; len(issues) != 2 ||
		issues[0].Index != 1 || issues[0].Field != "key" ||
		issues[1].Index != 2 || issues[1].Field != "value" {
		t.Errorf("batch issues = %+v, want duplicate key at index 1 and invalid value at index 2", issues)
	}
	if got := s.Rules(); !maps.Equal(got, initial) {
		t.Errorf("rules after rejection = %v, want %v", got, initial)
	}
}

func TestEditorAppliesBatchOnlyAfterSuccessfulSave(t *testing.T) {
	initial := map[string]string{"example.test": "DIRECT"}
	s, err := selector.NewEditor(initial)
	if err != nil {
		t.Fatal(err)
	}
	entries := []rules.Entry{{Key: "WWW.EXAMPLE.TEST.", Value: "HTTP/0451"}}
	want := map[string]string{"example.test": "HTTP/451"}
	wantErr := errors.New("save failed")
	err = s.SetRulesBeforeApply(entries, func(checked map[string]string) error {
		if !maps.Equal(checked, want) {
			t.Errorf("rules to save = %v, want %v", checked, want)
		}
		if got := s.Rules(); !maps.Equal(got, initial) {
			t.Errorf("active rules during save = %v, want %v", got, initial)
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) || !maps.Equal(s.Rules(), initial) {
		t.Fatalf("after failed save: error = %v, rules = %v; want %v, %v", err, s.Rules(), wantErr, initial)
	}
	if err := s.SetRulesBeforeApply(entries, func(map[string]string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := s.Rules(); !maps.Equal(got, want) {
		t.Errorf("rules after successful save = %v, want %v", got, want)
	}
}

func TestSelectorBatchPublishesWholeSnapshots(t *testing.T) {
	s := newSelector(t, map[string]string{"one.test": "DIRECT", "two.test": "DIRECT"})
	update := make(chan error, 1)
	go func() {
		for i := range 200 {
			value := "RESET"
			if i%2 == 1 {
				value = "DIRECT"
			}
			if err := s.SetRules(t.Context(), []rules.Entry{{Key: "one.test", Value: value}, {Key: "two.test", Value: value}}); err != nil {
				update <- err
				return
			}
		}
		update <- nil
	}()
	for range 200 {
		snapshot := s.Rules()
		if snapshot["one.test"] != snapshot["two.test"] {
			t.Errorf("Rules() returned a partial batch: %v", snapshot)
			break
		}
	}
	if err := <-update; err != nil {
		t.Fatal(err)
	}
}

func TestSelectorBatchReusesNormalizedUpstream(t *testing.T) {
	s := newSelector(t, map[string]string{"one.test": "PROXY=proxy.test:3128"})
	if err := s.SetRules(t.Context(), []rules.Entry{
		{Key: "two.test", Value: "PROXY=Proxy.TEST:3128"},
		{Key: "three.test", Value: "PROXY=http://proxy.test:3128/path"},
	}); err != nil {
		t.Fatal(err)
	}
	first := s.SelectFor("one.test")
	for _, key := range []string{"two.test", "three.test"} {
		if got := s.SelectFor(key); got.Upstream() == nil || got.Upstream() != first.Upstream() {
			t.Errorf("SelectFor(%q) = %+v, want the same upstream URL as one.test", key, got)
		}
	}
}
