package main

import (
	"github.com/baldaworks/backoffice/bootstrap"
	laravel "go.laravel.com"
)

func main() { laravel.Run(bootstrap.Options()) }
