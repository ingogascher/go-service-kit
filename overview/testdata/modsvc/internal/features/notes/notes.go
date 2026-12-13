// Package notes keeps notes and announces them.
package notes

import (
	"github.com/ingogascher/go-service-kit/jsonhttp"
	"github.com/ingogascher/go-service-kit/messaging"
)

// Start answers and sends.
func Start() {
	_ = jsonhttp.NewServeMux()
	_ = messaging.QueueName("modsvc", "note.added.v1")
}
