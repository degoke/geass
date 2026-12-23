set -eu
image=/var/lib/geass/customers.xfs
dir=/var/lib/geass/customers
unit=var-lib-geass-customers.mount

has_quota() { awk -v dir="$dir" '$2 == dir && $3 == "xfs" && $4 ~ /prjquota/ { found = 1 } END { exit !found }' /proc/mounts; }

if ! command -v mkfs.xfs >/dev/null || ! command -v xfs_quota >/dev/null; then
  echo "Installing xfsprogs"
  if command -v apt-get >/dev/null; then
    apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq xfsprogs >/dev/null
  elif command -v dnf >/dev/null; then
    dnf install -y -q xfsprogs
  elif command -v zypper >/dev/null; then
    zypper --non-interactive --quiet install xfsprogs
  else
    echo "Install xfsprogs, and run the installer again" >&2
    exit 1
  fi
fi

if has_quota; then
  echo "The disk is mounted already"
  exit 0
fi
if [ ! -d "$dir" ]; then
  mkdir -p "$dir"
  # Nothing can write under the mount point while the disk is not mounted.
  chattr +i "$dir" 2>/dev/null || true
fi

if [ ! -e "$image" ]; then
  gib=$(df -Pk /var/lib/geass | awk 'NR == 2 { print int($4 / 2 / 1024 / 1024) }')
  if [ "$gib" -lt 4 ]; then
    echo "A management server needs 8 GiB of free disk for customers' datastores" >&2
    exit 1
  fi
  echo "Reserving $gib GiB"
  rm -f "$image.new"
  (umask 077 && fallocate -l "${gib}G" "$image.new")
  mkfs.xfs -q "$image.new"
  mv "$image.new" "$image"
fi

cat > "/etc/systemd/system/$unit" <<UNIT
[Unit]
Description=Disk of Geass customers' datastores
Before=k3s.service

[Mount]
What=$image
Where=$dir
Type=xfs
Options=loop,prjquota

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now "$unit"
if ! has_quota; then
  echo "$dir is not mounted with project quotas" >&2
  exit 1
fi
