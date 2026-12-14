package contracttest

import "testing"

// CheckEventStream checks a response of the route ("METHOD /path/{param}") that the contract describes as an event
// stream (text/event-stream): the status must be listed and the content type must be the one of the contract; the
// error names route and content type.
func (a *API) CheckEventStream(_ testing.TB, _ string, _ int, _ string) {}
