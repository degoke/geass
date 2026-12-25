#!/usr/bin/env bash
# Joins five real servers in four places to one organization, and checks that their pods reach each other through the encrypted
# network of docs/hosted-architecture.md ("Network between the servers").
#
#   - cloud1 and cloud2 are in two clouds: two VPCs that are not connected, so they meet only at their public addresses;
#   - office1 and office2 are behind one office router, and have no public address and no open port;
#   - clinic1 is behind a router that changes the source port, and has the private address of office1.
#
# IT SPENDS MONEY, about 0.35 USD an hour. It makes 8 EC2 machines (16 vCPUs), 4 VPCs, and a private DNS zone, and deletes them at
# the end. The management server is in the default VPC. The machine "client" is also the router of the clinic.
#
#   AWS_PROFILE=<profile> AWS_REGION=<region> MOVE_AWS_ACCOUNT=<account id> make test-server-network-aws
#
# With MOVE_KEEP=1 the resources stay. `hack/server-network-aws-test.sh down` deletes them. Phases run alone when they are named:
#   hack/server-network-aws-test.sh up install join network break down
set -euo pipefail
export MOVE_TAG="${MOVE_TAG:-geass-network-test}" SECRETS_IMAGE="${SECRETS_IMAGE:-geass-secrets:v0.0.0-network}"
# shellcheck source=hack/management-move-test.sh
. "$(dirname "$0")/management-move-test.sh"
eval "$(declare -f phase_down | sed '1s/phase_down/base_down/')"

SERVERS=(cloud1 cloud2 office1 office2 clinic1)
PRIVATE_A=10.40.1.10 # office1 and clinic1
PRIVATE_B=10.40.1.11 # office2
ip_of() { echo "$1"; } # names of the file below
SSH=(ssh -F "$DIR/ssh_config")
each() { # each COMMAND...: with every server's name after it, at the same time
  local s pids=() failed=0
  for s in "${SERVERS[@]}"; do "$@" "$s" & pids+=("$!"); done
  for s in "${pids[@]}"; do wait "$s" || failed=1; done
  return "$failed"
}

# ---- the machines -------------------------------------------------------------------------------------------------------

network() { # network NAME CIDR: a VPC with a public subnet; prints VPC, subnet, and route table
  local vpc subnet gateway table
  vpc="$(aws ec2 create-vpc --cidr-block "$2.0.0/16" --tag-specifications "$(tags vpc "$1")" --query Vpc.VpcId --output text)"
  aws ec2 modify-vpc-attribute --vpc-id "$vpc" --enable-dns-hostnames
  subnet="$(aws ec2 create-subnet --vpc-id "$vpc" --cidr-block "$2.0.0/24" --tag-specifications "$(tags subnet "$1")" --query Subnet.SubnetId --output text)"
  gateway="$(aws ec2 create-internet-gateway --tag-specifications "$(tags internet-gateway "$1")" --query InternetGateway.InternetGatewayId --output text)"
  aws ec2 attach-internet-gateway --internet-gateway-id "$gateway" --vpc-id "$vpc"
  table="$(aws ec2 describe-route-tables --filters "Name=vpc-id,Values=$vpc" --query 'RouteTables[0].RouteTableId' --output text)"
  aws ec2 create-route --route-table-id "$table" --destination-cidr-block 0.0.0.0/0 --gateway-id "$gateway" >/dev/null
  echo "$vpc $subnet $table"
}
inside() { # inside NAME VPC ROUTER: a subnet whose way out is the router
  local subnet table
  subnet="$(aws ec2 create-subnet --vpc-id "$2" --cidr-block 10.40.1.0/24 --availability-zone "$(aws ec2 describe-instances --instance-ids "$3" \
    --query 'Reservations[0].Instances[0].Placement.AvailabilityZone' --output text)" --tag-specifications "$(tags subnet "$1-inside")" --query Subnet.SubnetId --output text)"
  table="$(aws ec2 create-route-table --vpc-id "$2" --tag-specifications "$(tags route-table "$1-inside")" --query RouteTable.RouteTableId --output text)"
  aws ec2 associate-route-table --route-table-id "$table" --subnet-id "$subnet" >/dev/null
  aws ec2 modify-instance-attribute --instance-id "$3" --no-source-dest-check
  aws ec2 create-route --route-table-id "$table" --destination-cidr-block 0.0.0.0/0 --instance-id "$3" >/dev/null
  echo "$subnet"
}
launch() { # launch NAME TYPE GROUP SUBNET GB [options...]
  aws ec2 run-instances --image-id "$AMI" --instance-type "$2" --key-name "$TAG" --security-group-ids "$3" --subnet-id "$4" \
    --metadata-options HttpTokens=required,HttpPutResponseHopLimit=1 \
    --block-device-mappings "DeviceName=/dev/sda1,Ebs={VolumeSize=$5,VolumeType=gp3,Encrypted=true,DeleteOnTermination=true}" \
    --tag-specifications "$(tags instance "$1")" "$(tags volume "$1")" --query 'Instances[0].InstanceId' --output text "${@:6}"
}
public_ip() { aws ec2 describe-instances --instance-ids "$1" --query 'Reservations[0].Instances[0].PublicIpAddress' --output text; }
router() { # router [UDP-PORT]: what a router does at its start. With a port, UDP leaves from that one
  cat <<END
#!/bin/sh
sysctl -w net.ipv4.ip_forward=1
out=\$(ip -o route get 1.1.1.1 | sed 's/.* dev \([^ ]*\).*/\1/'); me=\$(ip -o route get 1.1.1.1 | sed 's/.* src \([^ ]*\).*/\1/')
${1:+iptables -t nat -A POSTROUTING -s 10.40.1.0/24 -o \$out -p udp --sport 51820 -j SNAT --to-source \$me:$1}
iptables -t nat -A POSTROUTING -s 10.40.1.0/24 -o \$out -j MASQUERADE
END
}

phase_up() {
  right_account
  [ -x "$INSTALLER" ] || { echo "$INSTALLER is not there: run make test-server-network-aws" >&2; exit 1; }
  [ -z "$(aws ec2 describe-vpcs --filters "Name=tag:Project,Values=$TAG" --query 'Vpcs[].VpcId' --output text)" ] ||
    { echo "Resources of an earlier run exist: run $0 down" >&2; exit 1; }
  log "four places that are not connected, a management server, and a private DNS zone"
  rm -f "$DIR/state" "$DIR/known_hosts"
  [ -f "$DIR/key" ] || ssh-keygen -q -t ed25519 -N "" -C "$TAG" -f "$DIR/key"
  aws ec2 import-key-pair --key-name "$TAG" --public-key-material "fileb://$DIR/key.pub" --tag-specifications "$(tags key-pair key)" >/dev/null
  AMI="$(aws ssm get-parameter --name /aws/service/canonical/ubuntu/server/24.04/stable/current/amd64/hvm/ebs-gp3/ami-id --query Parameter.Value --output text)"
  local me name vpcs=() hub cloud1 cloud2 office clinic
  me="$(curl -fsS https://checkip.amazonaws.com)/32"
  hub=("$(aws ec2 describe-vpcs --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text)")
  hub+=("$(aws ec2 describe-subnets --filters "Name=vpc-id,Values=${hub[0]}" --query 'Subnets[0].SubnetId' --output text)")
  read -ra cloud1 <<<"$(network cloud1 10.20)"; read -ra cloud2 <<<"$(network cloud2 10.30)"
  read -ra office <<<"$(network office 10.40)"; read -ra clinic <<<"$(network clinic 10.40)"
  vpcs=("${hub[0]}" "${cloud1[0]}" "${cloud2[0]}" "${office[0]}" "${clinic[0]}")
  [[ "${vpcs[*]}" =~ ^vpc-[^\ ]+(\ vpc-[^\ ]+){4}$ ]] || { echo "A network was not made: is the account at its limit of VPCs?" >&2; exit 1; }
  group() { aws ec2 create-security-group --group-name "$TAG-$1" --description "Geass network test: $1" --vpc-id "$2" --tag-specifications "$(tags security-group "$1")" --query GroupId --output text; }
  open() { aws ec2 authorize-security-group-ingress --group-id "$1" --protocol "$2" --port "$3" --cidr "$4" >/dev/null; }
  local g_hub g_cloud1 g_cloud2 g_office g_clinic
  g_hub="$(group hub "${hub[0]}")"; g_cloud1="$(group cloud1 "${cloud1[0]}")"; g_cloud2="$(group cloud2 "${cloud2[0]}")"
  g_office="$(group office "${office[0]}")"; g_clinic="$(group clinic "${clinic[0]}")"
  for name in "$g_hub" "$g_cloud1" "$g_cloud2" "$g_office" "$g_clinic"; do open "$name" tcp 22 "$me"; done
  open "$g_hub" tcp 80 0.0.0.0/0; open "$g_hub" tcp 443 0.0.0.0/0
  # What the documentation asks a customer to open, on the servers that have a public address. The routers let nothing in.
  for name in "$g_cloud1" "$g_cloud2"; do open "$name" udp 51820 0.0.0.0/0; done
  open "$g_office" all all 10.40.0.0/16; open "$g_clinic" all all 10.40.0.0/16

  local old cloud1_id cloud2_id office_id client office1 office2 clinic1 in_office in_clinic
  local public=(--associate-public-ip-address)
  old="$(launch old t3.large "$g_hub" "${hub[1]}" 40 "${public[@]}")"
  cloud1_id="$(launch cloud1 t3.small "$g_cloud1" "${cloud1[1]}" 20 "${public[@]}")"
  cloud2_id="$(launch cloud2 t3.small "$g_cloud2" "${cloud2[1]}" 20 "${public[@]}")"
  office_id="$(launch office t3.micro "$g_office" "${office[1]}" 10 "${public[@]}" --user-data "$(router)")"
  client="$(launch client t3.micro "$g_clinic" "${clinic[1]}" 10 "${public[@]}" --user-data "$(router 40001)")"
  aws ec2 wait instance-running --instance-ids "$old" "$cloud1_id" "$cloud2_id" "$office_id" "$client"
  in_office="$(inside office "${office[0]}" "$office_id")"; in_clinic="$(inside clinic "${clinic[0]}" "$client")"
  office1="$(launch office1 t3.small "$g_office" "$in_office" 20 --private-ip-address "$PRIVATE_A")"
  office2="$(launch office2 t3.small "$g_office" "$in_office" 20 --private-ip-address "$PRIVATE_B")"
  clinic1="$(launch clinic1 t3.small "$g_clinic" "$in_clinic" 20 --private-ip-address "$PRIVATE_A")"
  aws ec2 wait instance-running --instance-ids "$office1" "$office2" "$clinic1"
  OLD_IP="$(public_ip "$old")"; CLOUD1_IP="$(public_ip "$cloud1_id")"; CLOUD2_IP="$(public_ip "$cloud2_id")"
  OFFICE_IP="$(public_ip "$office_id")"; CLIENT_IP="$(public_ip "$client")"; MAIL_IP="$CLIENT_IP"
  open "$g_clinic" tcp 1025 "$OLD_IP/32"
  save OLD_IP CLOUD1_IP CLOUD2_IP OFFICE_IP CLIENT_IP MAIL_IP

  {
    host() { printf 'Host %s\n  HostName %s\n  HostKeyAlias %s\n' "$1" "$2" "$1"; [ -z "${3:-}" ] || printf '  ProxyCommand ssh -F "%s/ssh_config" -W %%h:%%p %s\n' "$DIR" "$3"; }
    host old "$OLD_IP"; host cloud1 "$CLOUD1_IP"; host cloud2 "$CLOUD2_IP"; host office "$OFFICE_IP"; host client "$CLIENT_IP"
    host office1 "$PRIVATE_A" office; host office2 "$PRIVATE_B" office; host clinic1 "$PRIVATE_A" client
    printf 'Host *\n  User ubuntu\n  IdentityFile "%s/key"\n  IdentitiesOnly yes\n  UserKnownHostsFile "%s/known_hosts"\n  StrictHostKeyChecking accept-new\n' "$DIR" "$DIR"
    printf '  ConnectTimeout 10\n  ServerAliveInterval 15\n  LogLevel ERROR\n  ControlMaster auto\n  ControlPath "%s/%%n"\n  ControlPersist 60\n' "$DIR"
  } > "$DIR/ssh_config"

  aws route53 create-hosted-zone --name "$DOMAIN" --caller-reference "$TAG-$(date +%s)" --vpc "VPCRegion=$AWS_REGION,VPCId=${vpcs[0]}" \
    --hosted-zone-config "Comment=$TAG,PrivateZone=true" >/dev/null
  for name in "${vpcs[@]:1}"; do aws route53 associate-vpc-with-hosted-zone --hosted-zone-id "$(zone_id)" --vpc "VPCRegion=$AWS_REGION,VPCId=$name" >/dev/null; done
  point_dns "$OLD_IP"

  phase_prepare
}
phase_prepare() {
  local name
  for name in old office client "${SERVERS[@]}"; do need 240 "$name answers over SSH" on "$name" true; done
  each prepare || { bad "the servers are prepared"; exit 1; }
  for name in "${SERVERS[@]}"; do check "$name is itself" test "$(on "$name" hostname)" = "$name"; done
  gzip -1 -c "$INSTALLER" | into old sh -c 'gunzip > /usr/local/bin/geass && chmod 755 /usr/local/bin/geass'
  on client sh -c 'export DEBIAN_FRONTEND=noninteractive; cloud-init status --wait >/dev/null; apt-get update -q && apt-get install -yq jq
    curl -fsSL https://github.com/axllent/mailpit/releases/download/v1.27.0/mailpit-linux-amd64.tar.gz | tar xz -C /usr/local/bin mailpit
    systemd-run -q --unit mail mailpit --smtp 0.0.0.0:1025 --listen 127.0.0.1:8025' >/dev/null 2>&1
}
prepare() { # the machine as a customer has it, plus the tools that the checks use
  on "$1" sh -c "cloud-init status --wait >/dev/null; hostnamectl set-hostname $1; echo insecure > /root/.curlrc
    export DEBIAN_FRONTEND=noninteractive; apt-get update -q && apt-get install -yq wireguard-tools tcpdump" >/dev/null 2>&1
  docker save "$SECRETS_IMAGE" | gzip -1 | into "$1" sh -c 'cat > /root/secrets-image.tar.gz'
}

phase_down() {
  local vpc id
  base_down || true # it cannot delete the DNS zone's networks, which are next
  for vpc in $(aws ec2 describe-vpcs --filters "Name=tag:Project,Values=$TAG" --query 'Vpcs[].VpcId' --output text); do
    for id in $(aws ec2 describe-internet-gateways --filters "Name=attachment.vpc-id,Values=$vpc" --query 'InternetGateways[].InternetGatewayId' --output text); do
      aws ec2 detach-internet-gateway --internet-gateway-id "$id" --vpc-id "$vpc"; aws ec2 delete-internet-gateway --internet-gateway-id "$id" >/dev/null
    done
    for id in $(aws ec2 describe-subnets --filters "Name=vpc-id,Values=$vpc" --query 'Subnets[].SubnetId' --output text); do aws ec2 delete-subnet --subnet-id "$id" >/dev/null; done
    for id in $(aws ec2 describe-route-tables --filters "Name=vpc-id,Values=$vpc" "Name=tag:Project,Values=$TAG" --query 'RouteTables[].RouteTableId' --output text); do aws ec2 delete-route-table --route-table-id "$id" >/dev/null; done
    aws ec2 delete-vpc --vpc-id "$vpc" >/dev/null
  done
  local left="" kind
  left+="$(aws ec2 describe-instances --filters "Name=tag:Project,Values=$TAG" Name=instance-state-name,Values=pending,running,stopping,stopped --query 'Reservations[].Instances[].InstanceId' --output text)"
  left+="$(aws ec2 describe-vpcs --filters "Name=tag:Project,Values=$TAG" --query 'Vpcs[].VpcId' --output text)"
  left+="$(aws ec2 describe-volumes --filters "Name=tag:Project,Values=$TAG" --query 'Volumes[].VolumeId' --output text)"
  left+="$(aws ec2 describe-internet-gateways --filters "Name=tag:Project,Values=$TAG" --query 'InternetGateways[].InternetGatewayId' --output text)"
  left+="$(aws ec2 describe-key-pairs --filters "Name=tag:Project,Values=$TAG" --query 'KeyPairs[].KeyName' --output text)$(zone_id)"
  [ -z "$left" ] || { echo "  STILL THERE: $left" >&2; return 1; }
  echo "  the networks are gone too" >&2
}

# ---- Geass --------------------------------------------------------------------------------------------------------------

phase_install() {
  log "a management server"
  on old sh -c 'umask 077; echo test-token > /root/smtp'
  geass_on old GEASS_SMTP_PASSWORD_FILE=/root/smtp "GEASS_MAIL_FROM=Geass <no-reply@${DOMAIN}>" "GEASS_SMTP_HOST=${MAIL_IP}" GEASS_SMTP_PORT=1025 GEASS_SMTP_SECURITY=none \
    -- install --management --domain "$DOMAIN"
  need 900 "the console answers, and so does the sign-up service behind it" visit GET /auth/sign-in '' -f
}

join_server() {
  on "$1" env HOME=/root sh -c "$(cat "$DIR/join-$1")" 2>&1 | sed "s/^/  $1 | /" > "$DIR/join-$1.log"
  grep '| geass' "$DIR/join-$1.log" >&2 || { tail -5 "$DIR/join-$1.log" >&2; return 1; }
  on "$1" sh -c "gunzip -c /root/secrets-image.tar.gz | k3s ctr images import - && k3s ctr images tag docker.io/library/${SECRETS_IMAGE} ghcr.io/degoke/${SECRETS_IMAGE}" >/dev/null
}
phase_join() {
  log "a customer signs up, and joins five servers with the console's command"
  local code join s
  visit POST /auth/api/email-otp/send-verification-otp '{"email":"ada@example.com","type":"sign-in"}' -H 'X-Geass-Sign-Up: 1' >/dev/null
  sleep 5
  code="$(on client sh -c 'curl -s http://127.0.0.1:8025/api/v1/message/latest | jq -r .Text' | grep -oE '\b[0-9]{6}\b' | head -1 || true)"
  [ -n "$code" ] || { bad "the sign-in code arrived by email"; exit 1; }
  visit POST /auth/api/sign-in/email-otp "{\"email\":\"ada@example.com\",\"name\":\"Ada\",\"otp\":\"${code}\"}" >/dev/null
  visit POST /auth/api/organization/create '{"name":"Ada Labs","slug":"ada-labs"}' >/dev/null
  check "the customer is signed in" session_works
  for s in "${SERVERS[@]}"; do
    join="$(visit POST /console/join-tokens | jq -r '.command // empty')"
    [ -n "$join" ] || { bad "the console gave a join command"; exit 1; }
    (umask 077; echo "$join" > "$DIR/join-$s")
  done
  if each join_server; then ok "all five servers ran the command"; else bad "all five servers ran the command"; fi
  CP="$(K old -n geass-customers get geasscontrolplanes -o jsonpath='{.items[0].metadata.name}')"
  save CP
  need 600 "the customer's control plane is ready" cp_ready old
  check "its servers use WireGuard" test "$(K old -n geass-customers get geasscontrolplanes "$CP" -o jsonpath='{.spec.serverNetwork}')" = WireGuard
  kubeconfig old
  need 300 "all five servers are ready" ready 5
  C old get nodes -o wide | sed 's/^/  /' >&2
}
ready() { [ "$(C old get nodes --no-headers | grep -c ' Ready ')" = "$1" ]; }

# ---- the network --------------------------------------------------------------------------------------------------------

# The join command adds an ID to the host name.
node_of() { C old get nodes -o name | sed -nE "s#^node/($1-[0-9a-f]{8})\$#\1#p"; }
without_id() { sed -E 's/^(.*)-[0-9a-f]{8} /\1 /'; }
agents() { [ "$(C old -n geass-system get daemonset geass-network -o jsonpath='{.status.numberReady}')" = 5 ]; }
probes() { [ "$(C old get daemonset probe -o jsonpath='{.status.numberReady}')" = 5 ]; }
pod_ip() { sed -n "s/^$1 //p" "$DIR/pods"; }
in_probe() { local s="$1"; shift; on "$s" sh -c "k3s crictl exec \$(k3s crictl ps -q --name '^probe\$' | head -1) $*"; }
reaches() { # reaches FROM TO: a small file from the other server's pod, not through the control plane
  [ "$(in_probe "$1" wget -qO- -T 3 "http://$(pod_ip "$2"):8080/name")" = "$2" ]
}
reaches_from() { local t; for t in "${SERVERS[@]}"; do [ "$t" = "$1" ] || reaches "$1" "$t" || return 1; done; }
all_reach() { each reaches_from; }
downloads() { # downloads FROM TO: 20 MB, and not at the speed of packets that the internet cuts in pieces
  local size=0 speed=0
  read -r size speed < <(on "$1" sh -c "nsenter -n -t \$(k3s crictl inspect -o go-template --template '{{.info.pid}}' \$(k3s crictl ps -q --name '^probe\$' | head -1)) \\
    curl -s -o /dev/null --max-time 60 -w '%{size_download} %{speed_download}\n' http://$(pod_ip "$2"):8080/big") || true
  check "$1 downloads 20 MB from $2, at $((speed * 8 / 1000000)) Mbit/s" test "$size" = 20971520 -a "$speed" -gt 6000000
}
endpoint() { # endpoint FROM TO: the address where one server sends the other's packets
  on "$1" sh -c "k=\$(wg show flannel-wg allowed-ips | grep -F '$(pod_ip "$2" | cut -d. -f1-3).' | cut -f1); wg show flannel-wg endpoints | grep -F \"\$k\" | cut -f2"
}

phase_network() {
  log "a pod on every server, and what each pod reaches"
  into old k3s kubectl --kubeconfig /root/customer.kubeconfig apply -f - >/dev/null <<'END'
apiVersion: apps/v1
kind: DaemonSet
metadata: {name: probe, namespace: default}
spec:
  selector: {matchLabels: {app: probe}}
  template:
    metadata: {labels: {app: probe}}
    spec:
      tolerations: [{operator: Exists}]
      containers:
      - name: probe
        image: busybox:1.37
        command: [sh, -c, "mkdir /www && echo ${NODE%-*} > /www/name && dd if=/dev/urandom of=/www/big bs=1M count=20 && exec httpd -f -p 8080 -h /www"]
        env: [{name: NODE, valueFrom: {fieldRef: {fieldPath: spec.nodeName}}}]
        readinessProbe: {tcpSocket: {port: 8080}}
---
apiVersion: v1
kind: Service
metadata: {name: probe, namespace: default}
spec: {selector: {app: probe}, ports: [{port: 80, targetPort: 8080}]}
END
  check_within 300 "the network agent runs on all five servers" agents
  need 300 "the probe runs on all five servers" probes
  C old get pods -l app=probe -o jsonpath='{range .items[*]}{.spec.nodeName} {.status.podIP}{"\n"}{end}' | without_id > "$DIR/pods"
  check_within 180 "every server's pods reach the pods of every other server" all_reach
  local s t
  for s in "${SERVERS[@]}"; do for t in "${SERVERS[@]}"; do
    [ "$s" = "$t" ] || printf '  %s -> %s at %s: %s\n' "$s" "$t" "$(endpoint "$s" "$t")" "$(reaches "$s" "$t" && echo yes || echo NO)" >&2
  done; done
  check "the two office servers talk directly, and not through the router" test "$(endpoint office1 office2)" = "$PRIVATE_B:51820"

  log "large transfers"
  for s in "${SERVERS[@]}"; do check_within 30 "packets between the servers fit the internet on $s" on "$s" grep -qx 1380 /sys/class/net/flannel-wg/mtu; done
  downloads cloud1 cloud2; downloads cloud2 office1; downloads office1 cloud1; downloads office1 office2; downloads office2 clinic1; downloads clinic1 cloud1

  log "the traffic between the servers is encrypted"
  on cloud1 sh -c "timeout 25 tcpdump -i \$(ip -o route get 1.1.1.1 | sed 's/.* dev \([^ ]*\).*/\1/') -s0 -w /root/outside.pcap host $CLOUD2_IP 2>/dev/null & timeout 25 tcpdump -i flannel-wg -s0 -w /root/tunnel.pcap 2>/dev/null & sleep 3; wait" &
  sleep 6
  in_probe cloud1 wget -qO- -T 3 "http://$(pod_ip cloud2):8080/geass-says-hello-in-the-clear" >/dev/null 2>&1 || true
  wait $!
  check "the words are in the tunnel" on cloud1 grep -aq geass-says-hello /root/tunnel.pcap
  check "and not in what leaves the server" on cloud1 sh -c 'test $(stat -c %s /root/outside.pcap) -gt 500 && ! grep -aq geass-says-hello /root/outside.pcap'

  log "names, services, and the way back to Geass"
  for s in "${SERVERS[@]}"; do check "$s finds a service by its name" in_probe "$s" wget -qO- -T 5 http://probe.default.svc.cluster.local/name; done
  for s in "${SERVERS[@]}"; do check "logs and terminals work on $s" right_terminal "$s"; done
  for s in "${SERVERS[@]}"; do check "metrics of $s are its own" own_metrics "$s"; done
  for s in "${SERVERS[@]}"; do echo "  the agent on $s uses $(agent_memory "$s") MB" >&2; done
}
right_terminal() { # office1 and clinic1 have one private address
  local pod; pod="$(C old get pods -l app=probe --field-selector "spec.nodeName=$(node_of "$1")" -o jsonpath='{.items[0].metadata.name}')"
  [ "$(C old exec "$pod" -- cat /www/name)" = "$1" ]
}
own_metrics() { local node; node="$(node_of "$1")"; [ "$(C old get --raw "/api/v1/nodes/$node/proxy/stats/summary" | jq -r .node.nodeName)" = "$node" ]; }
agent_memory() { C old get --raw "/api/v1/nodes/$(node_of "$1")/proxy/stats/summary" | jq '[.pods[] | select(.podRef.name | startswith("geass-network")) | .memory.workingSetBytes] | add / 1048576 | floor'; }

# ---- what goes wrong ----------------------------------------------------------------------------------------------------

phase_break() {
  local started=$SECONDS
  log "a server restarts"
  on office1 reboot || true
  sleep 15
  need 240 "office1 is up again" on office1 true
  kubeconfig old
  need 240 "its pod runs again" probe_is_back office1
  check_within 180 "and every server reaches every other one" all_reach

  log "two servers that cannot reach each other are named"
  on cloud1 iptables -I INPUT -p udp -s "$CLOUD2_IP" -j DROP; on cloud1 iptables -I OUTPUT -p udp -d "$CLOUD2_IP" -j DROP
  started=$SECONDS
  check_within 480 "the servers page names them" warned
  { issues || true; } | sed 's/^/  /' >&2
  echo "  after $((SECONDS - started)) s" >&2
  on cloud1 iptables -D INPUT -p udp -s "$CLOUD2_IP" -j DROP; on cloud1 iptables -D OUTPUT -p udp -d "$CLOUD2_IP" -j DROP
  check_within 180 "they connect again when the way is open" reaches cloud1 cloud2
  check_within 900 "and the warning goes away" not warned
}
probe_is_back() {
  C old get pods -l app=probe -o jsonpath='{range .items[?(@.status.phase=="Running")]}{.spec.nodeName} {.status.podIP}{"\n"}{end}' | without_id > "$DIR/pods" && [ -n "$(pod_ip "$1")" ] && in_probe "$1" true
}
issues() { visit GET /api/bootstrap | jq -r '[.. | .issues? // empty | .[]? | .message] | unique[]'; }
warned() { issues | grep 'cannot reach each other' >/dev/null; }

[ "${BASH_SOURCE[0]}" = "$0" ] || return 0
ALL=0
[ $# -gt 0 ] || { ALL=1; set -- up install join network break; }
trap finished EXIT
for phase in "$@"; do "phase_$phase"; done
