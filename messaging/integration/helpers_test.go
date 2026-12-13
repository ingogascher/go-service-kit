//go:build integration

package integration

import (
	"errors"
	"sort"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// errFirstAttempt is the failure of a handler at its first attempt.
var errFirstAttempt = errors.New("processing failed at the first attempt")

// errProcessing is a failed processing.
var errProcessing = errors.New("processing failed")

// allQueues are the queues of every consumer of every event of the registry.
func allQueues(reg rabbitmqsetup.Registry) []string {
	var out []string
	for name, e := range reg.Events {
		for _, c := range e.Consumers {
			out = append(out, messaging.QueueName(c, name))
		}
	}
	sort.Strings(out)
	return out
}
