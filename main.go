package main

import (
	"github.com/baldaworks/backoffice-v2/bootstrap"
	laravel "go.laravel.com"
)

func main() { laravel.Run(bootstrap.Options()) }
