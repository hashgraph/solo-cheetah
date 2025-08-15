#!/bin/bash
docker pull ghcr.io/hashgraph/solo-cheetah/cheetah:0.3.2
docker run --network=host \
-v $(pwd)/test/config/.cheetah:/app/config \
-v $(pwd)/tmp/solo-cheetah/data/hgcapp:/app/data \
-p 6060:6060 \
-p 6061:6061 \
-e S3_ACCESS_KEY=solo-cheetah \
-e S3_SECRET_KEY=change-me \
-e GCS_ACCESS_KEY=${GCS_ACCESS_KEY} \
-e GCS_SECRET_KEY=${GCS_SECRET_KEY} \
-d \
--name cheetah \
ghcr.io/hashgraph/solo-cheetah/cheetah:0.3.2 upload -c /app/config/s03.yaml;
docker logs -f cheetah

