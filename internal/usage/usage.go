package usage

import (
	"errors"
	"math"
	"strings"

	"github.com/ivanhxlabs/evalspan/internal/events"
)

const (
	notReported            = "the adapter reported no usage"
	notReportedBeforeBreak = "the adapter reported no usage before its events broke off"
	costMissing            = "the adapter listed the cost as missing"
	outOfRange             = "the adapter's usage added up to more than EvalSpan can total"

	Incomplete = "the reported usage may be incomplete"
)

func InputTokens(input, cacheRead, cacheWrite *int64) (*int64, error) {
	if input == nil {
		return nil, nil
	}
	var total int64
	for _, n := range []*int64{input, cacheRead, cacheWrite} {
		if n == nil {
			continue
		}
		if *n < 0 || total > math.MaxInt64-*n {
			return nil, errors.New("invalid or overflowing input token counts")
		}
		total += *n
	}
	return &total, nil
}

type Stream struct {
	Total     *events.Usage
	ReadErr   error
	Ended     bool
	Captured  *bool
	Truncated bool
}

type Live struct {
	Usage           *events.Usage
	CostUnknown     *string
	MayBeIncomplete bool
}

func FromStream(s Stream) Live {
	live := Live{Usage: s.Total}
	incomplete := s.ReadErr != nil || s.Truncated || !s.Ended || s.Captured == nil || !*s.Captured
	live.MayBeIncomplete = s.Total != nil && incomplete
	var reason string
	switch {
	case s.Total == nil && errors.Is(s.ReadErr, events.ErrUsageRange):
		reason = outOfRange
	case s.Total == nil && incomplete:
		reason = notReportedBeforeBreak
	case s.Total == nil:
		reason = notReported
	case s.Total.Cost == nil:
		reason = costMissing
	default:
		return live
	}
	live.CostUnknown = &reason
	return live
}

func Check(u *events.Usage, costUnknown *string) error {
	if costUnknown != nil && strings.TrimSpace(*costUnknown) == "" {
		return errors.New("blank reason for an unknown cost")
	}
	if u == nil {
		return nil
	}
	for _, n := range []*int64{u.InputTokens, u.OutputTokens} {
		if n != nil && *n < 0 {
			return errors.New("negative token count")
		}
	}
	if u.Cost != nil && *u.Cost < 0 {
		return errors.New("negative cost")
	}
	if (u.Cost == nil) != (costUnknown != nil) {
		return errors.New("a cost needs no reason, and a missing cost needs one")
	}
	return nil
}

type Reading struct {
	Recorded    bool
	Reported    bool
	Totals      events.Usage
	CostUnknown string
}

func Read(u *events.Usage, costUnknown *string) Reading {
	r := Reading{Recorded: u != nil || costUnknown != nil, Reported: u != nil}
	if u != nil {
		r.Totals = u.WithNormalizedCost()
	}
	if costUnknown != nil {
		r.CostUnknown = *costUnknown
	}
	return r
}
