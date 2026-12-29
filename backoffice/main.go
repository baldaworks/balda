package main

import (
	"github.com/baldaworks/balda/backoffice/bootstrap"
	laravel "go.laravel.com"
)

func main() { laravel.Run(bootstrap.Options()) }
