// Command gateway is the FluxCascade HTTP gateway entry point.
//
// STEP-00 only prints its version and exits; the HTTP server arrives in
// STEP-02. Keeping main tiny means the build/ldflags wiring is proven before
// any real behavior depends on it.
package main

import (
	"fmt"
	"os"
)

// version is overridden at build time with:
//
//	go build -ldflags "-X main.version=$(git describe --tags --always)"
//
// It defaults to "dev" so `go run ./cmd/gateway` works with no flags.
var version = "dev"

func main() {
	fmt.Printf("fluxcascade gateway %s\n", version)
	os.Exit(0)
}
