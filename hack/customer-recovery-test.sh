#!/usr/bin/env bash
# Overloads a customer's server, then destroys it, and restores each type of database from its backups on a new server.
#
#   - a new server keeps memory for its system, and so does one that joined before that existed;
#   - the server, and the management server, stay up while an app asks for more memory than there is, at once or slowly;
#   - each type of database sends its backups to the customer's own storage, which is not AWS and is tried before it is saved;
#   - after the server and its disk are gone, a new server joins and each database comes back with its rows;
#   - the management server sends a snapshot to the bucket each hour without a person.
#
# IT SPENDS MONEY, about 0.25 USD an hour, and takes about an hour. It waits for the hourly snapshot. It makes what
# hack/management-move-test.sh makes, under a name of its own, and deletes it at the end.
#
#   AWS_PROFILE=<profile> AWS_REGION=<region> MOVE_AWS_ACCOUNT=<account id> make test-customer-recovery
#
# The machines end themselves after 4 hours (MOVE_HOURS), in case this computer sleeps or loses its network.
#
# With MOVE_KEEP=1 the resources stay. `hack/customer-recovery-test.sh down` deletes them. Phases run alone when they are named:
#   hack/customer-recovery-test.sh up install join existing update storage databases backups overload leak leak_management destroy restore hourly down
set -euo pipefail
export MOVE_TAG="${MOVE_TAG:-geass-recovery-test}" SECRETS_IMAGE="${SECRETS_IMAGE:-geass-secrets:v0.0.0-recovery}"
export MOVE_DOMAIN="${MOVE_DOMAIN:-geass-recovery.test}" MOVE_CUSTOMER_TYPE="${MOVE_CUSTOMER_TYPE:-t3.medium}" MOVE_NEW_TYPE="${MOVE_NEW_TYPE:-t3.medium}"
# shellcheck source=hack/management-move-test.sh
. "$(dirname "$0")/management-move-test.sh"

ENGINES="postgres mysql mariadb sqlite"
ENVIRONMENT=production

api() { # api METHOD PATH [json]: the dashboard's API, as the customer who is signed in
  visit "$1" "/api/v1$2" "${3:-}" -w '\n%{http_code}\n' | {
    local reply; reply="$(cat)"
    printf '%s\n' "${reply%$'\n'*}"
    case "${reply##*$'\n'}" in 2??) ;; *) printf '  %s %s: %s\n' "$1" "$2" "$reply" >&2; return 1 ;; esac
  }
}
joined() { # joined MACHINE: a server runs the console's join script
  local command; command="$(visit POST /console/join-tokens | jq -r '.command // empty')"
  [ -n "$command" ] || { bad "the console gave a join command"; exit 1; }
  on "$1" env HOME=/root sh -c "$command" 2>&1 | grep '^geass' | sed "s/^/  $1 | /" >&2
}
node_ready() { [ "$(C old get node "$1" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}')" = True ]; }
keeps_memory() { # the numbers of the server are in KiB
  C old get node "$CUSTOMER_NODE" -o json |
    jq -e '[.status.capacity.memory, .status.allocatable.memory] | map(rtrimstr("Ki") | tonumber) | .[0] - .[1] >= 1000 * 1024'
}
ran_out() { # a pod of the greedy app was stopped
  C old -n default get pods -l app=hog -o json |
    jq -e 'any(.items[]; .status.reason == "Evicted" or any(.status.containerStatuses[]?; .restartCount > 0))'
}
secrets_image() {
  on "$1" sh -c "gunzip -c /root/secrets-image.tar.gz | k3s ctr images import - && k3s ctr images tag docker.io/library/${SECRETS_IMAGE} ghcr.io/degoke/${SECRETS_IMAGE}" >/dev/null
}
db() { C old -n geass-system get geassdatabases "$1" -o "jsonpath=$2"; }
running() { [ "$(db "$1" '{.status.conditions[?(@.type=="Ready")].status}')" = True ]; }
protected() { [ "$(db "$1" '{.status.backup.state}')" = Protected ]; }
name_of() { local v="DB_$1"; printf '%s' "${!v}"; }

# A statement in a database, run in a pod of the database itself.
sql() { # sql ENGINE DATABASE STATEMENT
  local engine="$1" name="$2" statement="$3" pod database ns="$NS"
  case "$engine" in
  postgres)
    pod="$(C old -n "$ns" get pod -l "cnpg.io/cluster=$name,cnpg.io/instanceRole=primary" -o jsonpath='{.items[0].metadata.name}')"
    database="$(C old -n "$ns" exec "$pod" -c postgres -- psql -U postgres -tAc "select datname from pg_database where not datistemplate and datname <> 'postgres'" | head -1)"
    C old -n "$ns" exec "$pod" -c postgres -- psql -U postgres -d "$database" -tAc "$statement" ;;
  mysql | mariadb)
    local password secret="$name-bootstrap" client=mysql
    [ "$engine" = mysql ] || client=mariadb
    password="$(C old -n "$ns" get secret "$secret" -o jsonpath='{.data.password}' | base64 -d)"
    pod="$(C old -n "$ns" get pods -o name | grep -E "/(geass-mysql-)?$name(-mysql)?-0$" | head -1)"
    database="$(C old -n "$ns" exec "$pod" -- env "MYSQL_PWD=$password" "$client" -h127.0.0.1 -uroot -N -B \
      -e "select schema_name from information_schema.schemata where schema_name not in ('mysql','sys','information_schema','performance_schema')" | head -1)"
    C old -n "$ns" exec "$pod" -- env "MYSQL_PWD=$password" "$client" -h127.0.0.1 -uroot -N -B -D "$database" -e "$statement" ;;
  sqlite)
    local path=execute parameter="" flag
    case "$statement" in select*) path=query; parameter='&level=strong' ;; esac
    flag="$(jq -nc --arg s "$statement" '[$s]')"
    C old -n "$ns" exec "deploy/$name" -- wget -q -O - --header 'Content-Type: application/json' --post-data "$flag" "http://127.0.0.1:4001/db/$path?pretty=0$parameter" ;;
  esac
}
has_row() { sql "$1" "$2" 'select v from marker' 2>/dev/null | grep "before-the-loss-$1" >/dev/null; }

phase_join() {
  log "a customer signs up, and joins a small server"
  local code
  visit POST /auth/api/email-otp/send-verification-otp '{"email":"ada@example.com","type":"sign-in"}' -H 'X-Geass-Sign-Up: 1' >/dev/null
  sleep 5
  code="$(on client sh -c 'curl -s http://127.0.0.1:8025/api/v1/message/latest | jq -r .Text' | grep -oE '\b[0-9]{6}\b' | head -1 || true)"
  [ -n "$code" ] || { bad "the sign-in code arrived by email"; exit 1; }
  visit POST /auth/api/sign-in/email-otp "{\"email\":\"ada@example.com\",\"name\":\"Ada\",\"otp\":\"${code}\"}" >/dev/null
  visit POST /auth/api/organization/create '{"name":"Ada Labs","slug":"ada-labs"}' >/dev/null
  joined customer
  CP="$(K old -n geass-customers get geasscontrolplanes -o jsonpath='{.items[0].metadata.name}')"
  CUSTOMER_NODE="$(on customer hostname)"
  save CP CUSTOMER_NODE
  need 600 "the customer's control plane is ready" cp_ready old
  kubeconfig old
  secrets_image customer
  need 300 "the server is ready" node_ready "$CUSTOMER_NODE"
  log "the server keeps memory for its system"
  C old get node "$CUSTOMER_NODE" -o json | jq -r '"  memory \(.status.capacity.memory), for apps \(.status.allocatable.memory)"' >&2
  check "the settings are on the server" on customer grep -q 'eviction-hard=memory.available' /etc/rancher/k3s/config.yaml.d/45-geass-reserve.yaml
  check "and it offers at least 1000 MiB less than it has" keeps_memory
}

phase_existing() {
  log "a server that joined before the reserve existed gets it, and its app is not restarted"
  app shop | apply old
  need 600 "the app answers" answers shop
  POD="$(pod_identity old)"
  on customer sh -c 'rm -f /etc/rancher/k3s/config.yaml.d/45-geass-reserve.yaml && systemctl restart k3s-agent'
  check_within 180 "the server offers more of its memory again" not keeps_memory
  # The operator looks at once when it starts, and each 30 minutes after that.
  K old -n geass-customers delete "$(K old -n geass-customers get pods -o name | grep -- "$CP-geass-" | head -1)" >/dev/null
  check_within 900 "the server keeps memory for its system" keeps_memory
  check_within 120 "the server is ready" node_ready "$CUSTOMER_NODE"
  check "the app's pod is the same one, never restarted" test "$(pod_identity old)" = "$POD"
}

# Storage that is not AWS, as a customer has it: SeaweedFS on the client machine, with a certificate that everybody trusts.
# sslip.io is a public DNS service that answers a name with the address in it.
refuses_strangers() { [ "$(on old curl -q -sS --max-time 10 -o /dev/null -w '%{http_code}' "https://$STORE/customer-backups/x")" = 403 ]; }
phase_storage() {
  log "the customer's own storage, which is not AWS"
  local group port
  STORE="${CLIENT_IP//./-}.sslip.io"; STORE_KEY="customer$RANDOM"; STORE_SECRET="$(openssl rand -hex 20)"
  save STORE STORE_KEY STORE_SECRET
  group="$(aws ec2 describe-security-groups --filters "Name=tag:Name,Values=$TAG-client" --query 'SecurityGroups[0].GroupId' --output text)"
  for port in 80 443; do aws ec2 authorize-security-group-ingress --group-id "$group" --protocol tcp --port "$port" --cidr 0.0.0.0/0 >/dev/null; done
  on client docker network create store >/dev/null
  on client docker run -d --name store --network store --restart always -e "AWS_ACCESS_KEY_ID=$STORE_KEY" -e "AWS_SECRET_ACCESS_KEY=$STORE_SECRET" \
    chrislusf/seaweedfs:4.48 mini -dir=/data -bucket=customer-backups -s3.autoCreateBucket=false >/dev/null 2>&1
  on client docker run -d --name caddy --network store --restart always -p 80:80 -p 443:443 caddy:2.10 caddy reverse-proxy --from "$STORE" --to store:8333 >/dev/null 2>&1
  need 300 "the storage answers with a certificate that is trusted, and wants a key" refuses_strangers
}

kept() { # kept: how many MiB less than it has the server offers, for the machine LEAK_ON
  L get node "$(leak_node)" -o json | jq '[.status.capacity.memory, .status.allocatable.memory] | map(rtrimstr("Ki") | tonumber) | (.[0] - .[1]) / 1024 | floor'
}
keeps_at_least() { [ "$(kept)" -ge "$1" ]; }
reserve_jobs_gone() { [ -z "$(C old -n geass-system get jobs -l geass.dev/memory-reserve -o name)" ]; }
phase_update() {
  log "an update of the management server gives both servers what they should keep"
  local pods
  # A setting that changes while the operator still watches its own change looks to it like a server that undid it.
  need 180 "the operator is done with the server" reserve_jobs_gone
  pods="$(K old -n geass-customers get pod "$CP-0" -o jsonpath='{.metadata.uid} {.status.containerStatuses[*].restartCount}')"
  on customer sh -c 'sed -i s/memory=[0-9]*Mi/memory=383Mi/ /etc/rancher/k3s/config.yaml.d/45-geass-reserve.yaml && systemctl restart k3s-agent'
  on old sh -c 'sed -i s/memory=[0-9]*Mi/memory=781Mi/ /etc/rancher/k3s/config.yaml.d/45-geass-reserve.yaml && systemctl restart k3s'
  LEAK_ON=customer; check_within 120 "the customer's server keeps less, as before the update" not keeps_at_least 1000
  LEAK_ON=old; check_within 120 "and so does the management server" not keeps_at_least 2400
  geass_on old -- upgrade
  # The operator looks when it starts. Here it is of the same release, so the update alone does not start it again.
  K old -n geass-customers delete "$(K old -n geass-customers get pods -o name | grep -- "$CP-geass-" | head -1)" >/dev/null
  check_within 300 "the management server keeps at least 2400 MiB" keeps_at_least 2400
  check_within 300 "the customer's control plane is ready" cp_ready old
  LEAK_ON=customer; check_within 900 "the customer's server keeps at least 1000 MiB" keeps_at_least 1000
  check "the customer's control plane was not restarted" test "$(K old -n geass-customers get pod "$CP-0" -o jsonpath='{.metadata.uid} {.status.containerStatuses[*].restartCount}')" = "$pods"
}

phase_databases() {
  log "the customer's storage in their project, and one database of each type"
  local engine name reply
  PROJECT="$(api POST /projects '{}' | jq -r '.project // .name // empty')"
  [ -n "$PROJECT" ] || PROJECT="$(C old -n geass-system get geassprojects -o jsonpath='{.items[-1:].metadata.name}')"
  save PROJECT
  api POST /connections "{\"name\":\"backups\",\"provider\":\"S3\",\"project\":\"$PROJECT\",\"endpoint\":\"https://$STORE\",\"accessKeyId\":\"$STORE_KEY\",\"secretAccessKey\":\"$STORE_SECRET\"}" >/dev/null
  if api POST "/projects/$PROJECT/backup-storage" '{"connection":"backups","bucket":"a-bucket-that-is-not-there-0c1f"}' >/dev/null 2>&1; then
    bad "storage that does not work is refused"; else ok "storage that does not work is refused"; fi
  check "the customer's storage is accepted" api POST "/projects/$PROJECT/backup-storage" "{\"connection\":\"backups\",\"bucket\":\"customer-backups\"}"
  for engine in $ENGINES; do
    api POST /databases "{\"project\":\"$PROJECT\",\"environment\":\"$ENVIRONMENT\",\"name\":\"shop-$engine\",\"engine\":\"$engine\"}" >/dev/null
  done
  sleep 5
  api POST "/projects/$PROJECT/deploy" "{\"environment\":\"$ENVIRONMENT\"}" >/dev/null
  for engine in $ENGINES; do
    name="$(C old -n geass-system get geassdatabases -o json | jq -r --arg e "$engine" --arg p "$PROJECT" '.items[] | select(.spec.project == $p and (.spec.engine | ascii_downcase) == $e) | .metadata.name' | head -1)"
    printf -v "DB_$engine" '%s' "$name"; save "DB_$engine"
    need 1200 "$engine runs" running "$name"
  done
  NS="$(db "$DB_postgres" '{.status.targetNamespace}')"; save NS
}

phase_backups() {
  log "a row in each database"
  local engine name
  for engine in $ENGINES; do
    sql "$engine" "$(name_of "$engine")" 'create table marker (v varchar(80))' >/dev/null
    sql "$engine" "$(name_of "$engine")" "insert into marker values ('before-the-loss-$engine')" >/dev/null
    check "$engine has the row" has_row "$engine" "$(name_of "$engine")"
  done

  log "backups that have the rows"
  for engine in mysql mariadb sqlite; do
    name="$(name_of "$engine")"
    check "$engine is backed up every hour" sh -c "[ \"\$(echo '$(C old -n "$NS" get cronjob "$name-backup" -o jsonpath='{.spec.schedule}')' | cut -d' ' -f2-)\" = '* * * *' ]"
    C old -n "$NS" create job --from="cronjob/$name-backup" "$name-backup-asked" >/dev/null
    need 600 "the backup of $engine ends" C old -n "$NS" wait --for=condition=complete --timeout=5s "job/$name-backup-asked"
  done
  sql postgres "$DB_postgres" 'select pg_switch_wal()' >/dev/null
  BACKED_UP="$(now)"; save BACKED_UP
  for engine in $ENGINES; do check_within 900 "$engine is protected" protected "$(name_of "$engine")"; done
}

phase_overload() {
  log "an app that asks for more memory than the server has, for 6 minutes"
  need 600 "the customer's other app answers" answers shop
  local before slow=0 down=0 i
  before="$(on customer cat /proc/sys/kernel/random/boot_id)"
  apply old <<'YAML'
apiVersion: apps/v1
kind: Deployment
metadata: {name: hog, namespace: default}
spec:
  replicas: 3
  selector: {matchLabels: {app: hog}}
  template:
    metadata: {labels: {app: hog}}
    spec:
      containers:
      - {name: hog, image: "busybox:1.37", command: [sh, -c, "sleep 5; tail /dev/zero"], resources: {requests: {memory: 64Mi}}}
YAML
  for i in $(seq 1 36); do
    perl -e 'alarm shift; exec @ARGV' 10 "${SSH[@]}" "ubuntu@$CUSTOMER_IP" true </dev/null || slow=$((slow + 1))
    answers shop >/dev/null || down=$((down + 1))
    sleep 8
  done
  C old -n default get pods -l app=hog --no-headers >&2 || true
  check "the memory did run out" ran_out
  check "the server answered over SSH each time ($slow of 36 were not)" test "$slow" -eq 0
  check "the other app answered, except for at most 2 of 36 times ($down were not)" test "$down" -le 2
  check "the server did not restart" test "$(on customer cat /proc/sys/kernel/random/boot_id)" = "$before"
  check "the server is ready" node_ready "$CUSTOMER_NODE"
  C old -n default delete deployment hog --wait=false >/dev/null
  for i in $ENGINES; do check_within 300 "$i has its row after the overload" has_row "$i" "$(name_of "$i")"; done
}

# The leaks run on the customer's server, or on the management server: LEAK_ON is the machine, and L asks its cluster.
LEAK_ON=customer
L() { if [ "$LEAK_ON" = customer ]; then C old "$@"; else K old "$@"; fi; }
leak_node() { if [ "$LEAK_ON" = customer ]; then echo "$CUSTOMER_NODE"; else on old hostname; fi; }
stopped() { # the pod was evicted, or its process was killed
  [ "$(L -n default get pod "$1" -o jsonpath='{.status.phase}')" = Failed ]
}
others() { # each pod with a memory reservation that is not the test's own, and how often it was restarted
  L get pods -A -o json | jq -r '.items[] | select((.metadata.labels.app // "" | test("^(leak|hog)$") | not) and .status.phase == "Running" and
    any(.spec.containers[]; .resources.requests.memory != null)) | "\(.metadata.namespace)/\(.metadata.name) \(.metadata.uid) \([.status.containerStatuses[].restartCount] | add)"' | sort
}
ready_since() { L get node "$1" -o jsonpath='{range .status.conditions[?(@.type=="Ready")]}{.status} {.lastTransitionTime}{end}'; }
# How often the whole machine ran out of memory. A limit of the pods that was reached is logged in other words.
ran_dry() { on "$LEAK_ON" sh -c 'journalctl -k -b --no-pager | grep -c " Out of memory: Killed" || true'; }
leak() { # leak NAME COMMAND: a pod that takes 20 MB more each second
  local name="$1" command="$2" before after dry since node
  node="$(leak_node)"; before="$(others)"; dry="$(ran_dry)"; since="$(ready_since "$node")"
  jq -n --arg name "$name" --arg command "$command" '{apiVersion: "v1", kind: "Pod", metadata: {name: $name, namespace: "default", labels: {app: "leak"}},
    spec: {restartPolicy: "Never", volumes: [{name: "m", emptyDir: {medium: "Memory"}}],
      containers: [{name: "leak", image: "python:3.13-alpine", command: ["sh", "-c", $command], resources: {requests: {memory: "64Mi"}}, volumeMounts: [{name: "m", mountPath: "/m"}]}]}}' |
    if [ "$LEAK_ON" = customer ]; then apply old; else into old k3s kubectl apply -f - >/dev/null; fi
  check_within 600 "the app was stopped" stopped "$name"
  L -n default get pod "$name" -o jsonpath='  {.status.reason} {.status.message} {.status.containerStatuses[0].state.terminated.reason}{"\n"}' >&2 || true
  sleep 20
  check "the server as a whole never ran out of memory" test "$(ran_dry)" = "$dry"
  check "the server was ready all the time" test "$(ready_since "$node")" = "$since"
  after="$(others)"
  check "nothing else that reserves memory was stopped or restarted" test "$after" = "$before"
  [ "$after" = "$before" ] || diff <(echo "$before") <(echo "$after") >&2 || true
  L -n default delete pod "$name" --wait=false >/dev/null || true
}
phase_leak() { phase_leak_own; phase_leak_files; }
phase_leak_own() {
  log "an app that leaks memory of its own, on the $LEAK_ON machine"
  leak leak-own 'exec python3 -c "
import time
held = []
while True: held.append(b\"x\" * 20000000); time.sleep(1)"'
}
phase_leak_files() {
  log "an app that leaks files in memory, which are not freed when its process is killed, on the $LEAK_ON machine"
  leak leak-files 'i=0; while :; do head -c 20000000 /dev/zero > /m/$i || exit 1; i=$((i+1)); sleep 1; done'
}
phase_leak_management() {
  LEAK_ON=old
  phase_leak
  check "the console still answers" session_works
  check "the customer's control plane still answers" node_ready "$CUSTOMER_NODE"
  LEAK_ON=customer
}

phase_destroy() {
  log "the customer's server and its disk are destroyed"
  aws ec2 terminate-instances --instance-ids "$CUSTOMER_ID" >/dev/null
  aws ec2 wait instance-terminated --instance-ids "$CUSTOMER_ID"
  LOST_AT="$(now)"; save LOST_AT
  check_within 180 "the server is not ready" not node_ready "$CUSTOMER_NODE"
  log "a new server joins"
  docker save "$SECRETS_IMAGE" | gzip | into new sh -c 'cat > /root/secrets-image.tar.gz'
  joined new
  secrets_image new
  need 300 "the new server is ready" node_ready "$(on new hostname)"
  C old delete node "$CUSTOMER_NODE" --wait=false >/dev/null
}

phase_restore() {
  log "each database is restored on the new server"
  local engine name archive started
  started="$(now)"
  for engine in $ENGINES; do
    name="$(name_of "$engine")"
    archive="$(db "$name" '{.status.backup.archive}')"
    api POST /databases/restore "{\"archive\":\"$archive\"}" >/dev/null || { bad "$engine starts to restore"; continue; }
    ok "$engine starts to restore"
  done
  for engine in $ENGINES; do
    name="$(C old -n geass-system get geassdatabases -o json | jq -r --arg e "$engine" '.items[] | select(.spec.restoreFrom != null and (.spec.engine | ascii_downcase) == $e) | .metadata.name' | head -1)"
    [ -n "$name" ] || { bad "$engine has a restored database"; continue; }
    check_within 1500 "$engine runs again" running "$name"
    check_within 120 "$engine has the row from before the loss" has_row "$engine" "$name"
  done
  printf '  all of it took %s s\n' "$(($(now) - started))" >&2
}

hourly_snapshot() { objects | awk '{print $1}' | grep '^geass/etcd-snapshot-' >/dev/null; }
phase_hourly() {
  log "the management server's own hourly snapshot"
  check "a schedule for each hour is set" on old sh -c 'grep -rqE "etcd-snapshot-schedule-cron.*[0-9]+ \* \* \* \*" /etc/rancher/k3s'
  check_within 3900 "a snapshot that nobody asked for is in the bucket" hourly_snapshot
}

ALL=0
[ $# -gt 0 ] || { ALL=1; set -- up install join existing update storage databases backups overload leak leak_management destroy restore hourly; }
trap finished EXIT
for phase in "$@"; do "phase_$phase"; done
