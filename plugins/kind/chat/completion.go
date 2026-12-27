package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"

	ir "github.com/iomgaa-ycz/godwit/internal/ir/chat"
)

type finishClass string

const (
	finishNatural       finishClass = "natural"
	finishTruncated     finishClass = "truncated"
	finishFiltered      finishClass = "filtered"
	finishUpstreamError finishClass = "upstream_error"
	finishUnknown       finishClass = "unknown"
	finishAbsent        finishClass = "absent"
)

var finishClasses = map[string]finishClass{
	"stop":                          finishNatural,
	"tool_calls":                    finishNatural,
	"function_call":                 finishNatural,
	"length":                        finishTruncated,
	"max_tokens":                    finishTruncated,
	"model_context_window_exceeded": finishTruncated,
	"content_filter":                finishFiltered,
	"refusal":                       finishFiltered,
	"sensitive":                     finishFiltered,
	"network_error":                 finishUpstreamError,
	"error":                         finishUpstreamError,
}

func classifyFinish(raw string) finishClass {
	if raw == "" {
		return finishAbsent
	}
	if c, ok := finishClasses[raw]; ok {
		return c
	}
	return finishUnknown
}

type summary struct {
	anyOutput bool

	body bool

	toolsPresent bool

	toolsOK bool

	nullArguments bool

	finishRaw string

	outputTokens float64
}

func summarize(res ir.Result, usage contract.Usage) summary {
	var text strings.Builder
	s := summary{finishRaw: res.FinishRaw, anyOutput: res.OtherText}
	for _, p := range res.Parts {
		switch p.Kind {
		case ir.ToolCall:
			s.toolsPresent = true
			s.anyOutput = true
		case ir.Text:
			text.WriteString(p.Text)
		}
		if p.Text != "" || p.MediaType != "" || p.Data != "" || p.URL != "" {
			s.anyOutput = true
		}
	}
	s.toolsOK = toolsOK(res.Parts, false)
	s.body = strings.TrimSpace(text.String()) != "" || (s.toolsPresent && s.toolsOK)
	s.nullArguments = !s.toolsOK && toolsOK(res.Parts, true)
	if q, ok := usage[OutputTokens]; ok && q.Source == contract.SourceMeasured {
		s.outputTokens = q.Value
	}
	return s
}

func toolsOK(parts []ir.Part, nullAsString bool) bool {
	seen := map[string]bool{}
	for _, p := range parts {
		if p.Kind != ir.ToolCall {
			continue
		}
		args := p.ArgsForm == ir.ArgsString || (nullAsString && p.ArgsForm == ir.ArgsNull)
		if p.ID == "" || seen[p.ID] || p.ToolType != "function" || p.Name == "" || !args {
			return false
		}
		seen[p.ID] = true
	}
	return true
}

func judge(s summary) *contract.Failure {
	finish := classifyFinish(s.finishRaw)
	given := finish != finishAbsent
	switch {

	case finish == finishUpstreamError:
		return transient(fmt.Sprintf("upstream_finish_error: the upstream ended the reply with finish reason %q", s.finishRaw))

	case s.toolsPresent && !s.toolsOK:
		switch {
		case finish == finishTruncated:
			return invalid("tool_truncated: a tool call was cut off by the length limit")
		case s.nullArguments:

			return invalid("tool_arguments_null: a tool call came with null arguments")
		}
		return transient("tool_incomplete: a tool call came without its id, type, name or arguments")

	case s.body:
		return nil

	case finish == finishTruncated:
		return invalid(fmt.Sprintf("length_without_content: the reply was cut off (finish reason %q) before any text", s.finishRaw))
	case finish == finishFiltered:

		return &contract.Failure{
			Category: contract.ResultInvalid, Refused: true,
			Message: fmt.Sprintf("filtered_without_content: the reply was filtered (finish reason %q) before any text", s.finishRaw),
		}

	case s.anyOutput && given:
		return nil

	case !s.anyOutput && s.outputTokens > 0 && given:
		return nil
	}

	return transient("empty_completion: the upstream produced nothing usable")
}

func transient(msg string) *contract.Failure {
	return &contract.Failure{Category: contract.Transient, Message: msg}
}

func invalid(msg string) *contract.Failure {
	return &contract.Failure{Category: contract.ResultInvalid, Message: msg}
}

func (kind) Complete(_ context.Context, _ *contract.Call, ans contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
	res, usage, err := collect(ans)
	if err != nil {
		return ans, err
	}
	if f := judge(summarize(res, usage)); f != nil {
		return ans, f
	}
	return ans, nil
}

func collect(ans contract.Answer) (ir.Result, contract.Usage, error) {
	switch {
	case ans.Result != nil && ans.Events != nil:
		return ir.Result{}, nil, &contract.InternalError{Message: "chat: answer has both a result and events"}
	case ans.Result != nil:
		res, ok := ans.Result.Payload.(ir.Result)
		if !ok {
			return ir.Result{}, nil, &contract.InternalError{
				Message: fmt.Sprintf("chat: result payload is %T, not the chat IR result", ans.Result.Payload),
			}
		}
		return res, ans.Result.Usage, nil
	case len(ans.Events) == 0:

		return ir.Result{}, nil, &contract.InternalError{Message: "chat: answer has neither a result nor events"}
	}
	var c ir.Collector
	var usage contract.Usage
	for i, ev := range ans.Events {
		p, ok := ev.Payload.(ir.Event)
		if !ok {
			return ir.Result{}, nil, &contract.InternalError{
				Message: fmt.Sprintf("chat: payload of event %d (%s) is %T, not the chat IR event", i, ev.Class, ev.Payload),
			}
		}
		c.Add(p)
		if ev.Usage != nil {
			usage = contract.MergeUsage(usage, ev.Usage)
		}
	}
	return c.Finish(), usage, nil
}
