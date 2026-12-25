#!/usr/bin/env bash
# Cuts the power of a management server that has a customer, and builds it again on a new EC2 machine from the backup bucket,
# the bucket's key, and the server token. It checks what docs/rebuilding-the-management-server.md promises, and measures what is
# lost. The command in rebuild() is the command of that runbook.
#
#   - a rebuild is refused while the old server runs, and with a wrong token, and can be run again after both;
#   - the control plane comes back with its data and its UID, and the customer's server reconnects with nothing done on it;
#   - an app that is deployed immediately after the control plane is back starts, although the customer's server saw newer
#     revisions of the cluster than the restored datastore has;
#   - the customer's app answers all the time, and its pod is never restarted;
#   - people are still signed in, can sign in again, and a person who signed up after the snapshot is known;
#   - a control plane from after the snapshot is reported, and is not back;
#   - all three kinds of copies go on from the new server.
#
# IT SPENDS MONEY, about 0.25 USD an hour. It makes what hack/management-move-test.sh makes, under a name of its own, and deletes it
# at the end.
#
#   AWS_PROFILE=<profile> AWS_REGION=<region> MOVE_AWS_ACCOUNT=<account id> make test-management-rebuild
#
# With MOVE_KEEP=1 the resources stay. `hack/management-rebuild-test.sh down` deletes them. Phases run alone when they are named:
#   hack/management-rebuild-test.sh up install customer before lose rebuild after finish down
set -euo pipefail
export MOVE_TAG="${MOVE_TAG:-geass-rebuild-test}" SECRETS_IMAGE="${SECRETS_IMAGE:-geass-secrets:v0.0.0-rebuild}"
# shellcheck source=hack/management-move-test.sh
. "$(dirname "$0")/management-move-test.sh"

LATE="after-the-snapshot"

rebuild() { # rebuild TOKEN-FILE: the command of the runbook
  geass_on new "GEASS_SERVER_TOKEN_FILE=$1" \
    "GEASS_ETCD_SNAPSHOTS_BUCKET=$BUCKET" "GEASS_ETCD_SNAPSHOTS_REGION=$AWS_REGION" "GEASS_ETCD_SNAPSHOTS_ACCESS_KEY=$KEY_ID" "GEASS_ETCD_SNAPSHOTS_SECRET_KEY=$KEY_SECRET" \
    -- rebuild --address "$NEW_IP"
}
refused() { # refused "words of the refusal" TOKEN-FILE
  if rebuild "$2" 2>"$DIR/refusal"; then bad "the rebuild was refused"; else ok "the rebuild was refused"; fi
  cat "$DIR/refusal" >&2
  check "and says why" grep -q "$1" "$DIR/refusal"
}
restore_point() { K old -n geass-system get geassbackuparchives -o jsonpath='{.items[*].status.restorePoints}' | grep . >/dev/null; }
revision() { C "$1" get --raw '/api/v1/namespaces/default/configmaps?limit=1' | jq -r .metadata.resourceVersion; }
signs_in() { # signs_in EMAIL COOKIES: with the code from a new email
  local code
  on client curl -ksS --max-time 20 -c "$2" -H "Origin: https://$CONSOLE" -H 'Content-Type: application/json' -H 'X-Geass-Sign-Up: 1' \
    -d "{\"email\":\"$1\",\"type\":\"sign-in\"}" "https://$CONSOLE/auth/api/email-otp/send-verification-otp" >/dev/null
  sleep 5
  code="$(on client sh -c 'curl -s http://127.0.0.1:8025/api/v1/message/latest | jq -r .Text' | grep -oE '\b[0-9]{6}\b' | head -1 || true)"
  on client curl -ksS --max-time 20 -b "$2" -c "$2" -H "Origin: https://$CONSOLE" -H 'Content-Type: application/json' \
    -d "{\"email\":\"$1\",\"name\":\"Test\",\"otp\":\"$code\"}" "https://$CONSOLE/auth/api/sign-in/email-otp" | grep "\"$1\"" >/dev/null
}
people() { # people MACHINE: the addresses in the sign-up database
  local name
  for name in $(database "$1" 'select datname from pg_database where not datistemplate'); do
    K "$1" -n geass-production exec geass-auth-db-1 -c postgres -- psql -U postgres -d "$name" -tAc 'select email from "user"' 2>/dev/null || true
  done
}
knows() { people "$1" | grep -x "$2" >/dev/null; }

phase_before() {
  log "the snapshot that the rebuild gets, and what happens after it"
  need 600 "the sign-up database has a backup" restore_point
  into old sh -c 'cat > /root/beat.sh' <<'EOF'
sql() { k3s kubectl -n geass-production exec geass-auth-db-1 -c postgres -- psql -U postgres -qtAc "$1"; }
sql "create table if not exists beat (at bigint)"
while :; do sql "insert into beat values ($(date +%s))"; sleep 1; done
EOF
  on old systemd-run -q --unit beat sh /root/beat.sh
  on old cat /var/lib/rancher/k3s/server/token | into new sh -c 'umask 077; cat > /root/server-token; echo "K10$(openssl rand -hex 32)::server:$(openssl rand -hex 16)" > /root/wrong-token'
  on old k3s etcd-snapshot save --name last-snapshot >/dev/null 2>&1
  SNAPSHOT_AT="$(now)"
  check "a person signs up after the snapshot" signs_in bob@example.com /root/bob
  check "and is in the sign-up database" knows old bob@example.com
  BOB_AT="$(now)"
  K old -n geass-customers get geasscontrolplanes "$CP" -o json |
    jq --arg name "$LATE" --arg host "$LATE-api.$DOMAIN" \
      '{apiVersion, kind, metadata: {name: $name, namespace: .metadata.namespace}, spec: (.spec | del(.port, .dashboard, .hostnames) | .apiHost = $host)}' |
    into old k3s kubectl apply -f - >/dev/null
  need 600 "a control plane from after the snapshot is ready" plane_ready old "$LATE"
  LATE_UID="$(K old -n geass-customers get geasscontrolplanes "$LATE" -o jsonpath='{.metadata.uid}')"
  check_within 150 "its first copy is in the bucket" has_copy "$LATE-$LATE_UID"
  save SNAPSHOT_AT BOB_AT LATE_UID

  log "a new machine refuses to take the place of a server that runs"
  refused "still answers" /root/server-token
}

phase_lose() {
  log "writes until the power is cut"
  into old sh -c 'cat > /root/writer.sh' <<'EOF'
while :; do k3s kubectl --kubeconfig /root/customer.kubeconfig --request-timeout 3s -n default create configmap "writer-$(date +%s%N)" >/dev/null; done
EOF
  local i age=0
  for i in 1 2 3; do on old sh -c "systemctl stop writer-$i 2>/dev/null; systemd-run -q --unit writer-$i sh /root/writer.sh"; done
  # PostgreSQL sends its log at least each 5 minutes, so this part of the log has the first beats and the second person.
  need 700 "the bucket has a part of the sign-up database's log from the last minutes" new_objects wals/ "$((BOB_AT + 300))"
  sleep 65
  # The worst time: 50 s after a copy of the customer's datastore, with the next one due after 60 s. Only the files in 0000/ are
  # new changes: Litestream makes the others from them, some seconds later.
  local deadline=$((SECONDS + 300))
  while [ "$age" -lt 50 ] || [ "$age" -gt 56 ]; do
    [ "$SECONDS" -lt "$deadline" ] || { bad "a copy of the customer's datastore is 50 s old"; exit 1; }
    sleep 1; age=$(($(now) - $(epoch "$(objects | awk -v p="geass-control-planes/geass-customers/$CP-$CP_UID/0000/" 'index($1, p) {print $2}' | sort | tail -1)")))
  done
  printf '  the last copy of the customer is %s s old\n' "$age" >&2
  REVISION="$(revision old)"
  LOST_AT="$(now)"
  # No shutdown and no sync: what is not in the bucket now is lost.
  on old sh -c 'echo 1 > /proc/sys/kernel/sysrq; echo o > /proc/sysrq-trigger' &
  sleep 10; kill $! 2>/dev/null || true
  "${SSH[@]}" -O exit "ubuntu@$OLD_IP" 2>/dev/null || true
  aws ec2 terminate-instances --instance-ids "$OLD_ID" >/dev/null
  aws ec2 wait instance-terminated --instance-ids "$OLD_ID"
  save REVISION LOST_AT
  ok "the old machine and its disk are gone"
  check "the customer's app answers without its control plane" answers shop
}

phase_rebuild() {
  log "a wrong token"
  refused "is not the token of the lost server" /root/wrong-token

  log "rebuild: DNS, and one command"
  REBUILD_AT="$(now)"
  point_dns "$NEW_IP"
  rebuild /root/server-token &
  local job=$!
  # As early as a customer can: the datastore is behind what the customer's server saw.
  until kubeconfig new 2>/dev/null && C new --request-timeout 3s get --raw /readyz >/dev/null 2>&1; do kill -0 "$job" 2>/dev/null || break; sleep 1; done
  BACK_AT="$(now)"
  printf '  the cluster was at revision %s, and is at %s\n' "$REVISION" "$(revision new)" >&2
  app early | apply new || true
  check_within 240 "an app that is deployed as soon as the control plane is back answers" answers early
  printf '  the cluster is at revision %s now\n' "$(revision new)" >&2
  if wait "$job"; then ok "the rebuild ended"; else bad "the rebuild ended"; fi
  REBUILT_AT="$(now)"
  save REBUILD_AT BACK_AT REBUILT_AT
}

keeps_metrics() { local n; n="$(metrics "$1" "$(now)")"; [ "${n:-0}" -gt 0 ]; }

phase_after() {
  local m=new last count
  log "what is back"
  check "the control plane has the UID it had, so its copies in the bucket are still its own" test "$(K "$m" -n geass-customers get geasscontrolplanes "$CP" -o jsonpath='{.metadata.uid}')" = "$CP_UID"
  check_within 180 "the customer's server reconnected with nothing done on it" node_fresh "$m" "$BACK_AT"
  check "the customer's data is there" test "$(C "$m" -n default get configmap marker -o jsonpath='{.data.when}')" = before-the-move
  check "and its encrypted Secrets" test "$(C "$m" -n default get secret marker -o jsonpath='{.data.value}' | base64 -d)" = a-secret-from-before
  check "its datastore has the limit of its volume" test "$(limit_of "$m" "$CP")" = 2097152
  check_within 180 "the control plane from before the customers' disk is ready" plane_ready "$m" "$BEFORE_DISK"
  check "with its data" test "$(B "$m" -n default get configmap marker -o jsonpath='{.data.when}')" = before-the-move
  check_within 60 "logs go through the agent's tunnel" C "$m" -n default logs deploy/shop --tail 1
  check "the app's pod is the same one, never restarted" test "$(pod_identity "$m")" = "$POD"
  check "the control plane has the new address" test "$(K "$m" -n geass-customers get geasscontrolplanes "$CP" -o jsonpath='{.spec.address}')" = "$NEW_IP"
  check "new control planes get the new address" test "$(K "$m" -n geass-control-planes get secret console -o jsonpath='{.data.address}' | base64 -d)" = "$NEW_IP"
  check_within 180 "the person is still signed in at the console" session_works
  check "and can sign in again" signs_in ada@example.com /root/ada-again
  check "the person who signed up after the snapshot is known" knows "$m" bob@example.com
  # The rebuild takes the newest snapshot, which is the hourly one when the run went past the hour. Then this one is back too.
  if K "$m" -n geass-customers get geasscontrolplanes "$LATE" >/dev/null 2>&1; then
    check "the control plane from after the test's snapshot is back, because an hourly snapshot is newer" test "$((LOST_AT / 3600 * 3600))" -gt "$SNAPSHOT_AT"
  else ok "the control plane from after the snapshot is not back"; fi
  check "but its copy is still in the bucket" has_copy "$LATE-$LATE_UID"

  log "what is lost"
  last="$(C "$m" -n default get configmaps -o name | sed -n 's/.*writer-\([0-9]\{10\}\).*/\1/p' | sort -n | tail -1)"
  printf '  the customer lost the last %s s of changes\n' "$((LOST_AT - ${last:-0}))" >&2
  check "at most 75 s" test "$((LOST_AT - ${last:-0}))" -le 75
  last="$(database "$m" 'select max(at) from beat' || true)"
  printf '  the sign-up database lost the last %s s\n' "$((LOST_AT - ${last:-0}))" >&2
  check "at most 330 s" test "$((LOST_AT - ${last:-0}))" -le 330
  printf '  the management cluster lost the %s s since the snapshot\n' "$((LOST_AT - SNAPSHOT_AT))" >&2
  printf '  the control plane was back %s s after the start, and the command ended after %s s\n' "$((BACK_AT - REBUILD_AT))" "$((REBUILT_AT - REBUILD_AT))" >&2

  log "the new server works, and sends its copies"
  C "$m" -n default create configmap after --from-literal=when=written-on-the-new-server >/dev/null
  check_within 240 "the datastore's copy in the bucket goes on, and restores" restored written-on-the-new-server
  check_within 600 "the sign-up database sends its backups" archiving "$m"
  database "$m" "select pg_logical_emit_message(true,'rebuild','x'); select pg_switch_wal()" >/dev/null || true
  check_within 300 "and its log" new_objects wals/ "$REBUILT_AT"
  count="$(snapshots)"
  on "$m" k3s etcd-snapshot save --name geass-after-move >/dev/null 2>&1 || true
  check "and the server its snapshots" test "$(snapshots)" -gt "$count"
  check_within 180 "the fleet's metrics are kept again" keeps_metrics "$m"
  check "nothing is left of the restore's configuration" not on "$m" sh -c 'ls /etc/rancher/k3s/config.yaml.d | grep -E "restore|no-agent"'
}

ALL=0
[ $# -gt 0 ] || { ALL=1; set -- up install customer before lose rebuild after finish; }
trap finished EXIT
for phase in "$@"; do "phase_$phase"; done
