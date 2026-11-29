#!/bin/sh
# Disposable test containers only; no production container or volume is touched.
set -eu
cd "$(dirname "$0")/.."
image=${BROWSER_IMAGE:-ziba-browser:zsy79}
prefix="zsy79-probe-$$"
network="$prefix-net"
fixture="$prefix-fixture"
service="$prefix-service"
cleanup() {
  docker rm -f "$service" "$fixture" >/dev/null 2>&1 || true
  docker network rm "$network" >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM
# Public address space, inside an INTERNAL network with no external routing,
# exercises production public-IP checks without weakening them for localhost.
docker network create --internal --subnet 11.79.0.0/24 "$network" >/dev/null
docker create --name "$fixture" --network "$network" --ip 11.79.0.2 --no-healthcheck \
  --memory 256m --entrypoint node "$image" /tmp/fixture.mjs >/dev/null
docker cp bench/fixture.mjs "$fixture:/tmp/fixture.mjs"
docker start "$fixture" >/dev/null
docker run -d --name "$service" --network "$network" --ip 11.79.0.3 \
  --init --memory "${MEMORY_MIB:-1536}m" --memory-swap "${MEMORY_MIB:-1536}m" \
  --shm-size 128m --read-only --tmpfs /tmp:size=512m,mode=1777 \
  --tmpfs /home/pwuser:size=64m,uid=1001,gid=1001,mode=700 \
  --cap-drop ALL --pids-limit 256 --restart unless-stopped "$image" >/dev/null
docker exec -i -e "STRICT=${STRICT:-1}" -e "WORKLOAD=${WORKLOAD:-[[\"/feed\",4,16],[\"/feed?mib=7.99\",4,16],[\"/challenge\",4,2],[\"/assets\",1],[\"/feed?mib=10\",1],[\"/gzip?mib=64\",1],[\"/slow\",6],[\"/feed\",4]]}" \
  "$service" node --input-type=module < bench/probe.mjs
if [ "${RECOVERY:-1}" = 1 ]; then
  docker exec -i "$service" node --input-type=module < bench/recovery.mjs
fi
docker logs "$service"
docker inspect "$service" --format 'restart_policy={{.HostConfig.RestartPolicy.Name}} restarts={{.RestartCount}} oom_killed={{.State.OOMKilled}}'
