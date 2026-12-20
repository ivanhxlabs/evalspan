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
	put := func(name string, known bool, value func() any) {
		if known {
			event[name] = value()
		} else {
			missing = append(missing, name)
		}
	}
	put("inputTokens", e.InputTokens != nil, func() any { return *e.InputTokens })
	put("outputTokens", e.OutputTokens != nil, func() any { return *e.OutputTokens })
	put("cost", e.Cost != nil, func() any { return *e.Cost })
	put("estimated", e.Estimated != nil, func() any { return *e.Estimated })
	if len(missing) > 0 {
		event["missing"] = missing
	}
	if e.Details != nil {
		event["details"] = e.Details
	}
	return event
}
