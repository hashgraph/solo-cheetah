#!/bin/bash
go install github.com/minio/mc@latest
docker pull minio/minio:latest
docker run --rm -d -p 9000:9000 -p 9001:9001 --name minio -e MINIO_ROOT_USER=solo-cheetah -e MINIO_ROOT_PASSWORD=changeme minio/minio server /data --console-address :9001;
#mc alias set local http://localhost:9000 solo-cheetah changeme
#mc mb local/cheetah
#mc ls local
