// Command auth-service runs the auth service of the project from the module go-service-kit.
package main

import "github.com/ingogascher/go-service-kit/auth"

func main() { auth.Main(auth.Options{}) }
