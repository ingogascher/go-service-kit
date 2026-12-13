// Command modsvc runs a service with its own slice on the building blocks of the module.
package main

import "modsvc/internal/features/notes"

func main() { notes.Start() }
