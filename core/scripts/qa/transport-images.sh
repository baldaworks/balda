#!/usr/bin/env bash
set -euo pipefail
root=$(mktemp -d)
fixture="$PWD/scripts/qa/testdata/rollback_probe.go"
trap 'rm -rf "$root"' EXIT
for role in old candidate; do
    ref=HEAD
    if [[ $role == old ]]; then ref=0034e7d6a0b9b170cfa3255ab8f1ceb7f49f8037; fi
    rev=$(git rev-parse --verify "$ref^{commit}")
    mkdir -p "$root/$role/src" "$root/$role/image"
    git -C .. archive "$rev" | tar -xC "$root/$role/src"
    (
        cd "$root/$role/src"
        pkg=./core/cmd/balda
        dockerfile=core/Dockerfile.release
        if [[ $role == old ]]; then
            pkg=./cmd/balda
            dockerfile=Dockerfile.release
            sed 's|github.com/baldaworks/balda/core/internal/|github.com/baldaworks/balda/internal/|g' "$fixture" > rollback_probe.go
            CGO_ENABLED=0 GOOS=linux go build -buildvcs=false -trimpath -o ../image/probe rollback_probe.go
        fi
        # Use the local module cache and the static release build flags.
        CGO_ENABLED=0 GOOS=linux go build -buildvcs=false -trimpath \
            -ldflags="-s -w -X main.version=qa-$role -X main.commit=$rev" \
            -o ../image/balda "$pkg"
        sed -n '/^FROM scratch/,$p' "$dockerfile" | sed 's|--from=builder /etc/ssl/certs/|./|;s|--from=builder /out/balda|./balda|' > ../image/Dockerfile
    )
    cp /etc/ssl/certs/ca-certificates.crt "$root/$role/image/"
    if [[ $role == old ]]; then
        printf 'FROM scratch\nCOPY probe /probe\nENTRYPOINT ["/probe"]\n' | docker build -q -t balda-transport-qa:probe -f - "$root/$role/image"
    fi
    docker build --label "org.opencontainers.image.revision=$rev" -q -t "balda-transport-qa:$role" "$root/$role/image"
    echo "$role $rev"
done
