// Command entgen runs Ent code generation with the repository's dependency
// graph. Keeping it in the module avoids the old x/tools version selected by
// `go run entgo.io/ent/cmd/ent@v0.14.6`, which is incompatible with Go 1.27.
package main

import (
	"flag"
	"fmt"
	"log"

	"entgo.io/ent/entc"
	"entgo.io/ent/entc/gen"
)

func main() {
	flag.Parse()
	if flag.NArg() != 2 {
		log.Fatalf("usage: entgen <schema-directory> <target-directory>")
	}

	if err := entc.Generate(flag.Arg(0), &gen.Config{Target: flag.Arg(1)}); err != nil {
		log.Fatalf("ent generation failed: %v", fmt.Errorf("%w", err))
	}
}
