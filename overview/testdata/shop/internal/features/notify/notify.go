package notify

import "bausteine/messaging"

// Start connects to the broker.
func Start() { _ = messaging.Client{} }
