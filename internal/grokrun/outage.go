package grokrun

import (
	"errors"
	"regexp"
	"strings"
)

// Outage says why a run failed when the cause was the provider and not the task, so
// that the same work could succeed on another model.
type Outage string

const (
	OutageNone Outage = ""
	// OutageLimit means the account has used up its plan or credit.
	OutageLimit Outage = "limit"
	// OutageModel means this model did not answer: it is overloaded, or the CLI does
	// not offer it. Other models of the same account may work.
	OutageModel Outage = "model"
	// OutageAccount means no model of this account can work: nobody is signed in, the
	// provider cannot be reached, or the CLI does not start.
	OutageAccount Outage = "account"
)

// ErrUnavailable marks an error of a one-off call that failed because of an Outage.
var ErrUnavailable = errors.New("the model is not available")

type unavailableError struct {
	error
	outage Outage
}

func (e unavailableError) Is(target error) bool { return target == ErrUnavailable }
func (e unavailableError) Unwrap() error        { return e.error }

// OutageOf is the outage that made a one-off call fail with err.
func OutageOf(err error) Outage {
	if e, ok := errors.AsType[unavailableError](err); ok {
		return e.outage
	}
	return OutageNone
}

// failure adds the outage of r, if there was one, to the error a one-off call returns.
func (r Result) failure(err error) error {
	if r.Outage == OutageNone {
		return err
	}
	return unavailableError{error: err, outage: r.Outage}
}

// What the CLIs print. grok adds the API's answer as JSON, and gives up after some
// minutes with retry_deadline. agy does not know any model while it is offline. A 403
// is missing on purpose: grok reports a model that declines the task that way.
var outagePatterns = []struct {
	outage Outage
	re     *regexp.Regexp
}{
	{OutageLimit, regexp.MustCompile(`(?i)you've hit your [^.]*limit|usage limit reached|credit balance is too low|"http_status":\s*429|\(status 429|RESOURCE_EXHAUSTED`)},
	{OutageAccount, regexp.MustCompile(`(?i)not signed in|please sign in|please run /login|invalid api key|"http_status":\s*401|\(status 401|background service was not ready|API Error: (connection|unable to connect)|error sending request`)},
	{OutageModel, regexp.MustCompile(`(?i)API Error: 5\d\d|overloaded|"error_kind":\s*"retry_deadline"|"http_status":\s*5\d\d|\(status 5\d\d|unknown model id|cannot use this model|not recognized as a known model|\bUNAVAILABLE\b`)},
}

// outageOf classifies a finished run. It reads only what the CLI itself reported:
// the reply is the agent's, and may be about somebody else's outage.
func outageOf(r Result) Outage {
	if r.Outage != OutageNone || r.Code == 0 || r.Code == 124 || r.Cancelled || r.MaxTurnsReached {
		return r.Outage
	}
	msg := r.Error
	if strings.TrimSpace(msg) == "" {
		msg = r.Stderr
	}
	for _, p := range outagePatterns {
		if p.re.MatchString(msg) {
			return p.outage
		}
	}
	return OutageNone
}

// claudeOutage reads the API status that claude reports with an api_error. No status
// means there was no answer at all.
func claudeOutage(ev claudeEvent) Outage {
	if ev.TerminalReason != "api_error" {
		return OutageNone
	}
	switch s := ev.APIErrorStatus; {
	case s == nil, *s == 401:
		return OutageAccount
	case *s == 429:
		return OutageLimit
	case *s >= 500:
		return OutageModel
	default:
		return OutageNone
	}
}
