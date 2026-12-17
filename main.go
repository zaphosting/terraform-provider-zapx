// Command terraform-provider-zapx is the Terraform provider for ZapX vServers
// by ZAP-Hosting.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/zaphosting/terraform-provider-zapx/internal/provider"
)

//go:generate go tool tfplugindocs generate --provider-name zapx

// version is set by GoReleaser.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers like delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/zaphosting/zapx",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
