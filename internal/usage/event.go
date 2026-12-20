package usage

type Event struct {
	InputTokens  *int64
	OutputTokens *int64
	Cost         *float64
	Estimated    *bool
	Details      map[string]any
}

func (e Event) Encode() map[string]any {
	event := map[string]any{"type": "usage"}
	missing := []string{}
	put(event, &missing, "inputTokens", e.InputTokens)
	put(event, &missing, "outputTokens", e.OutputTokens)
	put(event, &missing, "cost", e.Cost)
	put(event, &missing, "estimated", e.Estimated)
	if len(missing) > 0 {
		event["missing"] = missing
	}
	if e.Details != nil {
		event["details"] = e.Details
	}
	return event
}

func put[T any](event map[string]any, missing *[]string, name string, value *T) {
	if value == nil {
		*missing = append(*missing, name)
		return
	}
	event[name] = *value
}
