#!/usr/bin/env bash
# Moves a management server to a new EC2 machine and back, with a customer's server joined to it, and checks what
# docs/moving-the-management-server.md promises. The commands under "move" are the commands of its runbook.
#
#   - the customer signs up at the console and joins a server with the console's script;
#   - the bucket has the last write of the customer's datastore before the new server starts;
#   - both kinds of volume move: on the customers' disk, with a limit that was raised by hand, and in K3s's own storage, where
#     control planes from before that disk are;
#   - the control plane comes back with its data, the customer's server reconnects by the DNS name alone, and a new app deploys;
#   - the customer's app answers all the time, and its pod is never restarted;
#   - the sign-up database, its backups, and the metrics from before the move go on;
#   - an export that no import followed is undone with one command, and a server that customers already used goes back with the
#     same move in the other direction.
#
# IT SPENDS MONEY, about 0.25 USD an hour. It makes 4 EC2 machines, a private DNS zone, an S3 bucket, and an IAM user with an access key,
# and deletes them at the end. The names are in a private zone, so Let's Encrypt issues no certificate for them.
#
#   AWS_PROFILE=<profile> AWS_REGION=<region> MOVE_AWS_ACCOUNT=<account id> make test-management-move
#
# The machines end themselves after 4 hours (MOVE_HOURS), in case this computer sleeps or loses its network before it can
# delete them. The rest costs almost nothing, and `hack/management-move-test.sh down` deletes it.
#
# With MOVE_KEEP=1 the resources stay. `hack/management-move-test.sh down` deletes them. Phases run alone when they are named:
#   hack/management-move-test.sh up install customer undo move back finish down
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
INSTALLER="${INSTALLER:-$ROOT/bin/geass}"
SECRETS_IMAGE="${SECRETS_IMAGE:-geass-secrets:v0.0.0-move}"
: "${AWS_PROFILE:?name the AWS profile to use}" "${AWS_REGION:?name the AWS region to use}" "${MOVE_AWS_ACCOUNT:?name the AWS account that the profile must be of}"
export AWS_PROFILE AWS_REGION AWS_PAGER=""
TAG="${MOVE_TAG:-geass-move-test}"
DIR="${MOVE_DIR:-$HOME/.$TAG}"
DOMAIN="${MOVE_DOMAIN:-geass.test}"
CONSOLE="console.${DOMAIN}"
BUCKET="${TAG}-${MOVE_AWS_ACCOUNT}"

pass=0
fail=0
log() { printf '\n== [%4ds] %s\n' "$SECONDS" "$*" >&2; }
ok() { printf '  ok   %s\n' "$1" >&2; pass=$((pass + 1)); }
bad() { printf '  FAIL %s\n' "$1" >&2; fail=$((fail + 1)); }
check() { local what="$1"; shift; if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what"; fi; }
check_within() { # check_within SECONDS "what" command...
  local deadline=$((SECONDS + $1)) started=$SECONDS what="$2"; shift 2
  until "$@" >/dev/null 2>&1; do
    if [ "$SECONDS" -ge "$deadline" ]; then bad "$what"; return 0; fi
    sleep 2
  done
  ok "$what (after $((SECONDS - started)) s)"
}
need() { # like check_within, and the test cannot go on without it
  local before=$fail; check_within "$@"; [ "$fail" -eq "$before" ] || exit 1
}
not() { ! "$@"; }

# What the phases tell each other: NAME=value lines in a file of the test's own.
mkdir -p "$DIR"; chmod 700 "$DIR"
save() { local v; for v in "$@"; do printf '%s=%q\n' "$v" "${!v}" >> "$DIR/state"; done; }
# shellcheck disable=SC1091
[ ! -f "$DIR/state" ] || . "$DIR/state"

ip_of() { case "$1" in old) echo "$OLD_IP" ;; new) echo "$NEW_IP" ;; customer) echo "$CUSTOMER_IP" ;; client) echo "$CLIENT_IP" ;; esac; }
SSH=(ssh -i "$DIR/key" -o IdentitiesOnly=yes -o UserKnownHostsFile="$DIR/known_hosts" -o StrictHostKeyChecking=accept-new -o ConnectTimeout=10
  -o ServerAliveInterval=15 -o LogLevel=ERROR -o ControlMaster=auto -o "ControlPath=$DIR/%C" -o ControlPersist=60)
into() { local m="$1"; shift; "${SSH[@]}" "ubuntu@$(ip_of "$m")" "sudo $(printf '%q ' "$@")"; } # with standard input
on() { into "$@" </dev/null; }
K() { local m="$1"; shift; on "$m" k3s kubectl "$@"; }
geass_on() { # geass_on MACHINE [VAR=value...] -- args...
  local m="$1" vars=(HOME=/root); shift
  while [ "$1" != "--" ]; do vars+=("$1"); shift; done; shift
  on "$m" env "${vars[@]}" geass "$@" 2>&1 | sed "s/^/  $m | /" >&2
}

# ---- the machines -------------------------------------------------------------------------------------------------------

tags() { echo "ResourceType=$1,Tags=[{Key=Project,Value=$TAG},{Key=Name,Value=$TAG-$2}]"; }
right_account() {
  local account; account="$(aws sts get-caller-identity --query Account --output text)"
  [ "$account" = "$MOVE_AWS_ACCOUNT" ] || { echo "The profile $AWS_PROFILE is of account $account, and not of $MOVE_AWS_ACCOUNT" >&2; exit 1; }
}
zone_id() { aws route53 list-hosted-zones-by-name --dns-name "$DOMAIN" --query "HostedZones[?Name=='$DOMAIN.' && Config.Comment=='$TAG'].Id" --output text; }

phase_up() {
  right_account
  [ -x "$INSTALLER" ] || { echo "$INSTALLER is not there: run make test-management-move" >&2; exit 1; }
  [ -z "$(aws ec2 describe-instances --filters "Name=tag:Project,Values=$TAG" Name=instance-state-name,Values=pending,running,stopping,stopped \
    --query 'Reservations[].Instances[].InstanceId' --output text)" ] || { echo "Machines of an earlier run exist: run $0 down" >&2; exit 1; }
  log "machines, a private DNS zone, and a bucket"
  rm -f "$DIR/state" "$DIR/known_hosts"
  [ -f "$DIR/key" ] || ssh-keygen -q -t ed25519 -N "" -C "$TAG" -f "$DIR/key"
  aws ec2 import-key-pair --key-name "$TAG" --public-key-material "fileb://$DIR/key.pub" --tag-specifications "$(tags key-pair key)" >/dev/null
  local vpc ami me servers client
  vpc="$(aws ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text)"
  ami="$(aws ssm get-parameter --name /aws/service/canonical/ubuntu/server/24.04/stable/current/amd64/hvm/ebs-gp3/ami-id --query Parameter.Value --output text)"
  me="$(curl -fsS https://checkip.amazonaws.com)/32"
  group() { aws ec2 create-security-group --group-name "$TAG-$1" --description "Geass move test: $1" --vpc-id "$vpc" --tag-specifications "$(tags security-group "$1")" --query GroupId --output text; }
  open() { aws ec2 authorize-security-group-ingress --group-id "$1" --protocol tcp --port "$2" "${@:3}" >/dev/null; }
  servers="$(group servers)"; client="$(group client)"
  open "$servers" 80 --cidr 0.0.0.0/0; open "$servers" 443 --cidr 0.0.0.0/0; open "$servers" 22 --cidr "$me"; open "$servers" 22 --source-group "$servers"
  open "$client" 22 --cidr "$me"; open "$client" 1025 --source-group "$servers"
  # A computer that goes to sleep in the middle deletes nothing, so each machine ends itself. A cron job survives a restart.
  local end=""
  [ -n "${MOVE_KEEP:-}" ] || end="$(printf '#!/bin/sh\necho '"'"'* * * * * root [ "$(date +\%%s)" -lt %s ] || /usr/sbin/poweroff'"'"' > /etc/cron.d/end-of-test\n' "$(($(date +%s) + ${MOVE_HOURS:-4} * 3600))")"
  launch() { # launch NAME TYPE GROUP GB
    aws ec2 run-instances --image-id "$ami" --instance-type "$2" --key-name "$TAG" --security-group-ids "$3" \
      --instance-initiated-shutdown-behavior terminate --user-data "$end" \
      --metadata-options HttpTokens=required,HttpPutResponseHopLimit=1 \
      --block-device-mappings "DeviceName=/dev/sda1,Ebs={VolumeSize=$4,VolumeType=gp3,Encrypted=true,DeleteOnTermination=true}" \
      --tag-specifications "$(tags instance "$1")" "$(tags volume "$1")" --query 'Instances[0].InstanceId' --output text
  }
  OLD_ID="$(launch old t3.large "$servers" 40)"; NEW_ID="$(launch new "${MOVE_NEW_TYPE:-t3.large}" "$servers" 40)"
  CUSTOMER_ID="$(launch customer "${MOVE_CUSTOMER_TYPE:-t3.small}" "$servers" 30)"; CLIENT_ID="$(launch client t3.micro "$client" 10)"
  aws ec2 wait instance-running --instance-ids "$OLD_ID" "$NEW_ID" "$CUSTOMER_ID" "$CLIENT_ID"
  address() { aws ec2 describe-instances --instance-ids "$1" --query "Reservations[0].Instances[0].$2" --output text; }
  OLD_IP="$(address "$OLD_ID" PublicIpAddress)"; NEW_IP="$(address "$NEW_ID" PublicIpAddress)"
  CUSTOMER_IP="$(address "$CUSTOMER_ID" PublicIpAddress)"; CLIENT_IP="$(address "$CLIENT_ID" PublicIpAddress)"
  MAIL_IP="$(address "$CLIENT_ID" PrivateIpAddress)"
  save OLD_ID NEW_ID CUSTOMER_ID CLIENT_ID OLD_IP NEW_IP CUSTOMER_IP CLIENT_IP MAIL_IP

  aws route53 create-hosted-zone --name "$DOMAIN" --caller-reference "$TAG-$(date +%s)" --vpc "VPCRegion=$AWS_REGION,VPCId=$vpc" \
    --hosted-zone-config "Comment=$TAG,PrivateZone=true" >/dev/null
  point_dns "$OLD_IP"
  aws s3api create-bucket --bucket "$BUCKET" --create-bucket-configuration "LocationConstraint=$AWS_REGION" >/dev/null
  aws s3api put-bucket-tagging --bucket "$BUCKET" --tagging "TagSet=[{Key=Project,Value=$TAG}]"
  # The policy that the documentation gives, for this bucket only.
  aws iam create-user --user-name "$TAG" --tags "Key=Project,Value=$TAG" >/dev/null
  aws iam put-user-policy --user-name "$TAG" --policy-name move-test --policy-document "{\"Version\":\"2012-10-17\",\"Statement\":[
    {\"Effect\":\"Allow\",\"Action\":\"s3:*\",\"Resource\":[\"arn:aws:s3:::$BUCKET\",\"arn:aws:s3:::$BUCKET/*\"]},
    {\"Effect\":\"Allow\",\"Action\":[\"iam:CreateUser\",\"iam:PutUserPolicy\",\"iam:CreateAccessKey\",\"iam:ListAccessKeys\",\"iam:DeleteAccessKey\",\"iam:DeleteUserPolicy\",\"iam:DeleteUser\"],
     \"Resource\":\"arn:aws:iam::$MOVE_AWS_ACCOUNT:user/geass-$BUCKET\"}]}"
  read -r KEY_ID KEY_SECRET < <(aws iam create-access-key --user-name "$TAG" --query 'AccessKey.[AccessKeyId,SecretAccessKey]' --output text)
  save KEY_ID KEY_SECRET

  for m in old new customer client; do need 180 "$m answers over SSH" on "$m" true; on "$m" cloud-init status --wait >/dev/null || true; done
  # The certificates are self-signed: the zone is private.
  for m in old new customer; do on "$m" sh -c 'echo insecure > /root/.curlrc'; done
  # A key for copies between the machines, so that nothing goes through this computer.
  on old ssh-keygen -q -t ed25519 -N "" -f /root/.ssh/id_ed25519
  local public; public="$(on old cat /root/.ssh/id_ed25519.pub)"
  on old cat /root/.ssh/id_ed25519 | into new sh -c 'umask 077; cat > /root/.ssh/id_ed25519'
  for m in old new customer; do echo "$public" | into "$m" sh -c 'cat > /root/.ssh/authorized_keys'; done
  gzip -1 -c "$INSTALLER" | into old sh -c 'gunzip > /usr/local/bin/geass && chmod 755 /usr/local/bin/geass'
  send old new /usr/local/bin/geass
  docker save "$SECRETS_IMAGE" | gzip | into customer sh -c 'cat > /root/secrets-image.tar.gz'
  on client sh -c 'export DEBIAN_FRONTEND=noninteractive; apt-get update -q && apt-get install -yq docker.io jq' >/dev/null 2>&1
  on client docker run -d --name mail --restart always -p 1025:1025 -p 127.0.0.1:8025:8025 axllent/mailpit:v1.27 >/dev/null
}
private_ip() { on "$1" hostname -I | cut -d' ' -f1; }
send() { # send FROM TO FILE: over the machines' own network
  on "$1" scp -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$3" "root@$(private_ip "$2"):$3"
}
point_dns() { # point_dns IP: every name under the domain, at that machine
  local change; change="$(aws route53 change-resource-record-sets --hosted-zone-id "$(zone_id)" --query ChangeInfo.Id --output text --change-batch \
    "{\"Changes\":[{\"Action\":\"UPSERT\",\"ResourceRecordSet\":{\"Name\":\"*.$DOMAIN\",\"Type\":\"A\",\"TTL\":60,\"ResourceRecords\":[{\"Value\":\"$1\"}]}}]}")"
  aws route53 wait resource-record-sets-changed --id "$change"
}

phase_down() {
  right_account
  log "delete everything that the test made in account $MOVE_AWS_ACCOUNT"
  local ids zone user k g
  ids="$(aws ec2 describe-instances --filters "Name=tag:Project,Values=$TAG" Name=instance-state-name,Values=pending,running,stopping,stopped --query 'Reservations[].Instances[].InstanceId' --output text)"
  # shellcheck disable=SC2086
  [ -z "$ids" ] || { aws ec2 terminate-instances --instance-ids $ids >/dev/null; aws ec2 wait instance-terminated --instance-ids $ids; }
  zone="$(zone_id)"
  if [ -n "$zone" ]; then
    k="$(aws route53 list-resource-record-sets --hosted-zone-id "$zone" --query "ResourceRecordSets[?Type=='A']" --output json)"
    [ "$k" = "[]" ] || aws route53 change-resource-record-sets --hosted-zone-id "$zone" --change-batch \
      "$(echo "$k" | jq '{Changes: [.[] | {Action: "DELETE", ResourceRecordSet: .}]}')" >/dev/null
    aws route53 delete-hosted-zone --id "$zone" >/dev/null
  fi
  aws s3api head-bucket --bucket "$BUCKET" >/dev/null 2>&1 && aws s3 rb "s3://$BUCKET" --force >/dev/null
  # Geass names the user of the database backups after the bucket.
  for user in "$TAG" "geass-$BUCKET"; do
    aws iam get-user --user-name "$user" >/dev/null 2>&1 || continue
    for k in $(aws iam list-access-keys --user-name "$user" --query 'AccessKeyMetadata[].AccessKeyId' --output text); do aws iam delete-access-key --user-name "$user" --access-key-id "$k"; done
    for k in $(aws iam list-user-policies --user-name "$user" --query 'PolicyNames[]' --output text); do aws iam delete-user-policy --user-name "$user" --policy-name "$k"; done
    aws iam delete-user --user-name "$user"
  done
  for g in $(aws ec2 describe-security-groups --filters "Name=tag:Project,Values=$TAG" --query 'reverse(sort_by(SecurityGroups,&GroupName))[].GroupId' --output text); do
    aws ec2 revoke-security-group-ingress --group-id "$g" --ip-permissions "$(aws ec2 describe-security-groups --group-ids "$g" --query 'SecurityGroups[0].IpPermissions' --output json)" >/dev/null
  done
  for g in $(aws ec2 describe-security-groups --filters "Name=tag:Project,Values=$TAG" --query 'SecurityGroups[].GroupId' --output text); do aws ec2 delete-security-group --group-id "$g" >/dev/null; done
  aws ec2 delete-key-pair --key-name "$TAG" >/dev/null
  rm -rf "$DIR"
  # Asked of each service: the tagging API lists deleted machines for an hour.
  ids="$(aws ec2 describe-volumes --filters "Name=tag:Project,Values=$TAG" --query 'Volumes[].VolumeId' --output text)$(zone_id)$(
    aws ec2 describe-security-groups --filters "Name=tag:Project,Values=$TAG" --query 'SecurityGroups[].GroupId' --output text)$(
    aws iam list-users --query "Users[?contains(UserName, '$TAG')].UserName" --output text)$(
    aws s3api list-buckets --query "Buckets[?Name=='$BUCKET'].Name" --output text)"
  [ -z "$ids" ] || { echo "  STILL THERE: $ids" >&2; return 1; }
  echo "  nothing is left" >&2
}

# ---- the management server and its customer -----------------------------------------------------------------------------

# The person at a browser. The client machine asks the VPC's resolver, and keeps the cookies.
visit() { # visit METHOD PATH [json] [curl args...]
  local method="$1" path="$2" body="${3:-}"; shift 2; [ $# -eq 0 ] || shift
  on client curl -ksS --max-time 20 -b /root/cookies -c /root/cookies -X "$method" -H "Origin: https://${CONSOLE}" -H 'Content-Type: application/json' \
    ${body:+-d "$body"} "$@" "https://${CONSOLE}${path}"
}
session_works() { visit GET /auth/api/get-session | grep '"ada@example.com"' >/dev/null; }
cp_ready() { plane_ready "$1" "$CP"; }
# The customer's cluster, asked with its admin kubeconfig on the machine that runs its control plane.
kubeconfig() { on "$1" sh -c "k3s kubectl -n geass-customers get secret ${CP}-kubeconfig -o jsonpath='{.data.value}' | base64 -d > /root/customer.kubeconfig"; }
C() { local m="$1"; shift; on "$m" k3s kubectl --kubeconfig /root/customer.kubeconfig "$@"; }
apply() { local m="$1"; shift; into "$m" k3s kubectl --kubeconfig /root/customer.kubeconfig apply -f - >/dev/null; }
epoch() { on client date -u -d "$1" +%s; }
node_fresh() { # the customer's server is Ready, and said so after this time (seconds since 1970)
  [ "$(epoch "$(C "$1" -n kube-node-lease get lease "$CUSTOMER_NODE" -o jsonpath='{.spec.renewTime}')")" -gt "$2" ] &&
    [ "$(C "$1" get node "$CUSTOMER_NODE" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}')" = True ]
}
now() { on client date +%s; }
app() { # app NAME: a Deployment behind the customer's own Traefik
  cat <<EOF
apiVersion: apps/v1
kind: Deployment
metadata: {name: $1, namespace: default}
spec:
  selector: {matchLabels: {app: $1}}
  template:
    metadata: {labels: {app: $1}}
    spec:
      containers:
      - {name: web, image: "traefik/whoami:v1.11", readinessProbe: {httpGet: {path: /health, port: 80}}}
---
apiVersion: v1
kind: Service
metadata: {name: $1, namespace: default}
spec: {selector: {app: $1}, ports: [{port: 80}]}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata: {name: $1, namespace: default}
spec: {rules: [{host: $1.example.com, http: {paths: [{path: /, pathType: Prefix, backend: {service: {name: $1, port: {number: 80}}}}]}}]}
EOF
}
answers() { on client curl -sf --max-time 3 -H "Host: $1.example.com" "http://${CUSTOMER_IP}/"; }
pod_identity() { C "$1" -n default get pod -l app=shop -o jsonpath='{range .items[*]}{.metadata.uid} {.status.containerStatuses[0].containerID} {.status.containerStatuses[0].restartCount}{end}'; }
metrics() { # metrics MACHINE TIME: how many samples of the fleet reporter there are in the hour before this time
  K "$1" get --raw "/api/v1/namespaces/geass-control-planes/services/geass-metrics:8428/proxy/api/v1/query?query=count_over_time(geass_fleet_reporter_up%5B1h%5D)&time=$2" |
    sed -n 's/.*"value":\[[0-9.]*,"\([0-9]*\)".*/\1/p'
}
database() { K "$1" -n geass-production exec geass-auth-db-1 -c postgres -- psql -U postgres -tAc "$2"; }
archiving() { [ "$(K "$1" -n geass-production get clusters.postgresql.cnpg.io geass-auth-db -o jsonpath='{.status.conditions[?(@.type=="ContinuousArchiving")].status}')" = True ]; }

phase_install() {
  log "a management server on the old machine, as docs/hosted-architecture.md installs it"
  on old sh -c 'umask 077; echo test-token > /root/smtp'
  geass_on old GEASS_SMTP_PASSWORD_FILE=/root/smtp "GEASS_MAIL_FROM=Geass <no-reply@${DOMAIN}>" "GEASS_SMTP_HOST=${MAIL_IP}" GEASS_SMTP_PORT=1025 GEASS_SMTP_SECURITY=none \
    "GEASS_ETCD_SNAPSHOTS_BUCKET=$BUCKET" "GEASS_ETCD_SNAPSHOTS_REGION=$AWS_REGION" "GEASS_ETCD_SNAPSHOTS_ACCESS_KEY=$KEY_ID" "GEASS_ETCD_SNAPSHOTS_SECRET_KEY=$KEY_SECRET" \
    -- install --management --domain "$DOMAIN" --etcd-snapshots
  need 900 "the console answers, and so does the sign-up service behind it" visit GET /auth/sign-in '' -f
  need 600 "the sign-up database sends its backups to the bucket" archiving old
}

phase_customer() {
  log "a customer signs up, makes an organization, and joins a server"
  local code join
  visit POST /auth/api/email-otp/send-verification-otp '{"email":"ada@example.com","type":"sign-in"}' -H 'X-Geass-Sign-Up: 1' >/dev/null
  sleep 5
  code="$(on client sh -c 'curl -s http://127.0.0.1:8025/api/v1/message/latest | jq -r .Text' | grep -oE '\b[0-9]{6}\b' | head -1 || true)"
  [ -n "$code" ] || { bad "the sign-in code arrived by email"; exit 1; }
  visit POST /auth/api/sign-in/email-otp "{\"email\":\"ada@example.com\",\"name\":\"Ada\",\"otp\":\"${code}\"}" >/dev/null
  visit POST /auth/api/organization/create '{"name":"Ada Labs","slug":"ada-labs"}' >/dev/null
  check "the customer is signed in" session_works
  join="$(visit POST /console/join-tokens | jq -r '.command // empty')"
  [ -n "$join" ] || { bad "the console gave a join command"; exit 1; }
  on customer env HOME=/root sh -c "$join" 2>&1 | grep '^geass' | sed 's/^/  customer | /' >&2
  CP="$(K old -n geass-customers get geasscontrolplanes -o jsonpath='{.items[0].metadata.name}')"
  CP_UID="$(K old -n geass-customers get geasscontrolplanes "$CP" -o jsonpath='{.metadata.uid}')"
  CUSTOMER_NODE="$(on customer sh -c 'echo "$(hostname)-$(cat /etc/rancher/node/id)"')"
  save CP CP_UID CUSTOMER_NODE
  need 600 "the customer's control plane is ready" cp_ready old
  kubeconfig old
  # The release's image is not published for this version.
  on customer sh -c "gunzip -c /root/secrets-image.tar.gz | k3s ctr images import - && k3s ctr images tag docker.io/library/${SECRETS_IMAGE} ghcr.io/degoke/${SECRETS_IMAGE}" >/dev/null

  log "the customer's app, and something that asks it 5 times a second from now to the end"
  app shop | apply old
  C old -n default create configmap marker --from-literal=when=before-the-move >/dev/null
  C old -n default create secret generic marker --from-literal=value=a-secret-from-before >/dev/null
  need 600 "the app answers through the customer's Traefik" answers shop
  POD="$(pod_identity old)"
  on client sh -c "cat > /root/prober.sh <<'EOF'
n=0
while :; do
  code=\$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 -H 'Host: shop.example.com' http://${CUSTOMER_IP}/); n=\$((n+1)); echo \$n > /root/prober.count
  [ \"\$code\" = 200 ] || echo \"\$(date +%s) \$code\" >> /root/prober.missed
  sleep 0.2
done
EOF
rm -f /root/prober.missed; systemctl stop prober 2>/dev/null; systemd-run -q --unit prober sh /root/prober.sh"
  sleep 60
  BEFORE="$(now)"
  SAMPLES="$(metrics old "$BEFORE")"
  check "the fleet's metrics are being kept (${SAMPLES:-no} samples)" test "${SAMPLES:-0}" -gt 0
  save POD BEFORE SAMPLES

  log "a limit that is raised by hand, and a control plane from before the customers' disk"
  check "the customer's datastore is on the customers' disk, with a limit" test "$(limit_of old "$CP")" = 2097152
  on old sh -c "folder=\$(ls -d ${DISK}/*_geass-customers_data-${CP}-0) && xfs_quota -x -c \"limit -p bhard=3g \$(stat -c %i \"\$folder\")\" $DISK"
  check "the limit is raised" test "$(limit_of old "$CP")" = "$RAISED"
  K old -n geass-customers get geasscontrolplanes "$CP" -o json |
    jq --arg name "$BEFORE_DISK" --arg host "$BEFORE_DISK-api.$DOMAIN" \
      '{apiVersion, kind, metadata: {name: $name, namespace: .metadata.namespace}, spec: (.spec | del(.port, .dashboard, .hostnames) | .apiHost = $host | .storage.storageClassName = "local-path")}' |
    into old k3s kubectl apply -f - >/dev/null
  need 600 "a second control plane is ready" plane_ready old "$BEFORE_DISK"
  BEFORE_DISK_UID="$(K old -n geass-customers get geasscontrolplanes "$BEFORE_DISK" -o jsonpath='{.metadata.uid}')"
  save BEFORE_DISK_UID
  check "its datastore is in K3s's own storage" on old sh -c "ls -d /var/lib/rancher/k3s/storage/*_geass-customers_data-${BEFORE_DISK}-0"
  # Litestream opens a new datastore after its first interval of one minute, and uploads nothing when it is stopped before.
  check_within 150 "its first copy is in the bucket" has_copy "$BEFORE_DISK-$BEFORE_DISK_UID"
  B old -n default create configmap marker --from-literal=when=before-the-move >/dev/null
}

DISK=/var/lib/geass/customers
RAISED=3145728
BEFORE_DISK="before-the-disk"
plane_ready() { [ "$(K "$1" -n geass-customers get geasscontrolplanes "$2" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}')" = True ]; }
# The second control plane has no server, and is asked inside its own pod.
B() { local m="$1"; shift; K "$m" -n geass-customers exec "${BEFORE_DISK}-0" -c k3s -- kubectl "$@"; }
limit_of() { # limit_of MACHINE CONTROL-PLANE: in KiB
  on "$1" sh -c "id=\$(stat -c %i ${DISK}/*_geass-customers_data-$2-0) && xfs_quota -x -c 'report -p -N -b' $DISK | awk -v id=\"#\$id\" '\$1 == id {print \$4}'"
}
limited() { # the customer cannot take more than the limit, and can take less
  on "$1" sh -c "cd ${DISK}/*_geass-customers_data-${CP}-0 && fallocate -l 100M probe && rm probe && ! fallocate -l 3200M probe; s=\$?; rm -f probe; exit \$s"
}
disk_mounted() { on "$1" grep -Eq "$DISK xfs .*prjquota" /proc/mounts; }
missed() { on client sh -c 'cat /root/prober.missed 2>/dev/null | wc -l'; }

# What holds after every move. The markers were written on the first server.
check_moved() { # check_moved MACHINE STARTED
  local m="$1" started="$2" count
  check "the control plane has the UID it had, so its copies in the bucket are still its own" test "$(K "$m" -n geass-customers get geasscontrolplanes "$CP" -o jsonpath='{.metadata.uid}')" = "$CP_UID"
  kubeconfig "$m"
  check_within 180 "the customer's server reconnected with nothing done on it" node_fresh "$m" "$started"
  check "the customer's data is there" test "$(C "$m" -n default get configmap marker -o jsonpath='{.data.when}')" = before-the-move
  check "and its encrypted Secrets" test "$(C "$m" -n default get secret marker -o jsonpath='{.data.value}' | base64 -d)" = a-secret-from-before
  check "the limit that was raised by hand is still there" test "$(limit_of "$m" "$CP")" = "$RAISED"
  check "and it stops the datastore from growing past it" limited "$m"
  check_within 180 "the control plane from before the customers' disk is ready" plane_ready "$m" "$BEFORE_DISK"
  check "with its data" test "$(B "$m" -n default get configmap marker -o jsonpath='{.data.when}')" = before-the-move
  check_within 60 "logs go through the agent's tunnel" C "$m" -n default logs deploy/shop --tail 1
  check "the app's pod is the same one, never restarted" test "$(pod_identity "$m")" = "$POD"
  check_within 180 "the person is still signed in at the console" session_works
  check "the metrics from before the move are there" test "$(metrics "$m" "$BEFORE")" -ge "$SAMPLES"
  check "the control plane has the new address" test "$(K "$m" -n geass-customers get geasscontrolplanes "$CP" -o jsonpath='{.spec.address}')" = "$(ip_of "$m")"
  database "$m" "select pg_logical_emit_message(true,'move','x'); select pg_switch_wal()" >/dev/null || true
  check_within 300 "the sign-up database goes on sending its log to the bucket" new_objects wals/ "$started"
  count="$(snapshots)"
  on "$m" k3s etcd-snapshot save --name geass-after-move >/dev/null 2>&1 || true
  check "and so does the server its snapshots" test "$(snapshots)" -gt "$count"
}
objects() { aws s3api list-objects-v2 --bucket "$BUCKET" --query 'Contents[].[Key,LastModified]' --output text; }
new_objects() { objects | awk -v p="$1" 'index($1, p) {print $2}' | sort | tail -1 | grep . >/dev/null && [ "$(epoch "$(objects | awk -v p="$1" 'index($1, p) {print $2}' | sort | tail -1)")" -gt "$2" ]; }
has_copy() { objects | grep "^geass-control-planes/geass-customers/$1/" >/dev/null; }
snapshots() { objects | grep -c '^geass/geass-after-move' || true; }

# The highest row of a customer's datastore, on the disk of a server that is turned off, and in the bucket.
MAX_ROW='import sqlite3,sys; print(sqlite3.connect(sys.argv[1]).execute("select max(id) from kine").fetchone()[0])'
row_on_disk() { # row_on_disk MACHINE CONTROL-PLANE
  on "$1" sh -c "rm -rf /root/db && mkdir /root/db && cp \$(ls -d ${DISK}/*_geass-customers_data-$2-0 /var/lib/rancher/k3s/storage/*_geass-customers_data-$2-0 2>/dev/null)/server/db/state.db* /root/db/ && python3 -c '$MAX_ROW' /root/db/state.db"; }
restore() { # restore CONTROL-PLANE UID
  on client sh -c "umask 077; rm -rf /root/ls; mkdir -p /root/ls; cat > /root/ls/config.yml <<'EOF'
dbs:
- path: /data/state.db
  replica: {type: s3, bucket: ${BUCKET}, path: geass-control-planes/geass-customers/$1-$2, region: ${AWS_REGION}}
EOF
docker run --rm -u 0 -v /root/ls:/data -e LITESTREAM_ACCESS_KEY_ID=${KEY_ID} -e LITESTREAM_SECRET_ACCESS_KEY=${KEY_SECRET} litestream/litestream:0.5.21-scratch restore -config /data/config.yml -o /data/restored.db /data/state.db"
}
row_in_bucket() { restore "$1" "$2" >/dev/null 2>&1 && on client python3 -c "$MAX_ROW" /root/ls/restored.db; }
restored() { restore "$CP" "$CP_UID" && on client grep -aq "$1" /root/ls/restored.db; }

export_server() { # export_server MACHINE FILE: with a customer that writes until the end
  on "$1" systemd-run -q --unit "writer-$(date +%s)" sh -c 'i=0; while k3s kubectl --kubeconfig /root/customer.kubeconfig --request-timeout 3s -n default create configmap writer-$(date +%s%N) >/dev/null; do i=$((i+1)); done'
  sleep 5
  geass_on "$1" -- move export "$2"
  local disk bucket
  disk="$(row_on_disk "$1" "$CP")"; bucket="$(row_in_bucket "$CP" "$CP_UID" || true)"
  check "the bucket has the customer's last write (row $disk on the disk, ${bucket:-none} in the bucket)" test "$disk" = "$bucket"
  disk="$(row_on_disk "$1" "$BEFORE_DISK")"; bucket="$(row_in_bucket "$BEFORE_DISK" "$BEFORE_DISK_UID" || true)"
  check "and that of the second control plane (row $disk on the disk, ${bucket:-none} in the bucket)" test "$disk" = "$bucket"
}

# ---- an export that is taken back ---------------------------------------------------------------------------------------

phase_undo() {
  log "export, and go back before the new server has started"
  export_server old /root/first.tar.gz
  check "the archive can be read by root only" test "$(on old stat -c %a /root/first.tar.gz)" = 600
  on old reboot || true
  "${SSH[@]}" -O exit "ubuntu@$OLD_IP" 2>/dev/null || true
  sleep 20
  need 180 "the old server is up again after a reboot" on old true
  check "K3s stays off after a reboot" not on old systemctl is-active k3s
  check "the customers' disk is mounted after a reboot" disk_mounted old
  check "nothing answers on the old server's port 443" not on client curl -ks --max-time 3 "https://${OLD_IP}/"
  check "the customer's app answers without its control plane" answers shop
  local started; started="$(now)"
  on old systemctl enable --now k3s
  need 600 "the old server is back" cp_ready old
  check_within 180 "the customer's server is connected again" node_fresh old "$started"

  log "a new machine refuses to start while the old server runs"
  send old new /root/first.tar.gz
  if geass_on new -- move import /root/first.tar.gz --address "$NEW_IP"; then bad "the import was refused"; else ok "the import was refused"; fi
  check "and nothing was unpacked" not on new test -e /var/lib/rancher/k3s/server
}

# ---- the move -----------------------------------------------------------------------------------------------------------

transfer() { # transfer FROM TO FILE: the move, as the runbook has it
  local from="$1" to="$2" file="$3" started; started="$(now)"
  export_server "$from" "$file"
  send "$from" "$to" "$file"
  point_dns "$(ip_of "$to")"
  geass_on "$to" -- move import "$file" --address "$(ip_of "$to")"
  MOVE_ENDED="$(now)"
  ok "moved from $from to $to in $((MOVE_ENDED - started)) s, with an archive of $(on "$to" du -m "$file" | cut -f1) MB"
}

phase_move() {
  log "move: export, copy, DNS, import"
  C old -n default create configmap last --from-literal=when=just-before-the-export >/dev/null
  transfer old new /root/move.tar.gz
  check_moved new "$MOVE_ENDED"
  check "what was written just before the export is there" test "$(C new -n default get configmap last -o jsonpath='{.data.when}')" = just-before-the-export
  check "new control planes get the new address" test "$(K new -n geass-control-planes get secret console -o jsonpath='{.data.address}' | base64 -d)" = "$NEW_IP"
  log "what still names the old address"
  K new get geassclusters,geasscontrolplanes,geassnodes,secrets,configmaps,ingresses,nodes -A -o json |
    jq -r --arg ip "$OLD_IP" --arg b64 "$(printf %s "$OLD_IP" | base64)" \
      '.items[] | select(del(.metadata.managedFields, .metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"]) | tostring | contains($ip) or contains($b64)) | "  still names it: \(.kind) \(.metadata.namespace)/\(.metadata.name)"' >&2 || true
  log "the new server works: a deploy, and the copies in the bucket"
  app second | apply new
  check_within 180 "an app that is deployed after the move answers" answers second
  C new -n default create configmap after --from-literal=when=written-on-the-new-server >/dev/null
  check_within 240 "the datastore's copy in the bucket goes on from the new server, and restores" restored written-on-the-new-server
}

phase_back() {
  log "go back after customers have used the new server: the same move in the other direction"
  on old sh -c 'k3s-uninstall.sh >/dev/null 2>&1; rm -rf /var/lib/rancher /etc/rancher /var/lib/geass/customers/*'
  transfer new old /root/back.tar.gz
  check_moved old "$MOVE_ENDED"
  check "what was written on the new server came back" test "$(C old -n default get configmap after -o jsonpath='{.data.when}')" = written-on-the-new-server
  C old -n default create configmap home --from-literal=when=written-after-going-back >/dev/null
  check_within 240 "the datastore's copy in the bucket goes on, and restores" restored written-after-going-back
}

phase_finish() {
  log "the customer's app, from the first check to the last"
  on client systemctl stop prober
  on client sh -c 'tail -20 /root/prober.missed 2>/dev/null' | sed 's/^/  missed | /' >&2 || true
  check "every one of $(on client cat /root/prober.count) requests was answered with 200 ($(missed) were not)" test "$(missed)" = 0
}

finished() {
  local status=$?
  printf '\n%d passed, %d failed, in %d s\n' "$pass" "$fail" "$SECONDS" >&2
  if [ "$ALL" = 1 ] && [ -z "${MOVE_KEEP:-}" ]; then phase_down; elif [ -d "$DIR" ]; then echo "The AWS resources are kept, and cost money. Delete them with: $0 down" >&2; fi
  [ "$status" -ne 0 ] || [ "$fail" -eq 0 ] || status=1
  exit "$status"
}
[ "${BASH_SOURCE[0]}" = "$0" ] || return 0 # hack/management-rebuild-test.sh uses the functions above
ALL=0
[ $# -gt 0 ] || { ALL=1; set -- up install customer undo move back finish; }
trap finished EXIT
for phase in "$@"; do "phase_$phase"; done
