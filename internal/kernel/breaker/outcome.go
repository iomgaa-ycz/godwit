package breaker

import "fmt"

type Outcome uint8

const (
	NoResult Outcome = iota + 1

	Success

	Failure

	Pushback

	Unreached

	SourceDead

	Answered

	Stopped

	InternalFault

	RejectedLocally
)

type feed uint8

const (
	feedNone feed = iota

	feedGood
	feedBad
)

type effect uint8

const (
	effNone effect = iota

	effAnswered

	effSuccess

	effFailure
)

type rule struct {
	health feed
	effect effect
}

var rules = map[Outcome]rule{
	NoResult:        {feedNone, effNone},
	Success:         {feedGood, effSuccess},
	Failure:         {feedBad, effFailure},
	Pushback:        {feedBad, effNone},
	Unreached:       {feedNone, effNone},
	SourceDead:      {feedBad, effNone},
	Answered:        {feedNone, effAnswered},
	Stopped:         {feedNone, effNone},
	InternalFault:   {feedNone, effNone},
	RejectedLocally: {feedNone, effNone},
}

func ruleOf(o Outcome) rule {
	r, ok := rules[o]
	if !ok {
		panic(fmt.Sprintf("breaker: unknown outcome %d", o))
	}
	return r
}
