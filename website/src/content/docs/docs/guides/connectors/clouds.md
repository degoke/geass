---
title: "Cloud connections for machines"
description: "Let Geass create and delete machines at Amazon EC2, DigitalOcean, Hetzner Cloud, or a webhook: least-privilege credentials, regions, sizes, and checks."
sidebar:
  label: Clouds for machines
---

A connection for machines holds the credentials that Geass uses to create and delete servers at a cloud.
[Pools](/docs/guides/node-pools/) use it, and so do servers that you add one at a time. Geass creates the machine,
sets it up over SSH, and joins it to your servers. This page tells you which credentials to make for each cloud, and
what is special about each cloud.

Geass can create machines at Amazon EC2, DigitalOcean, and Hetzner Cloud. For any other provider, Geass can call a
webhook: an HTTP service of your own.

:::caution
Read [How far to trust it](#how-far-to-trust-it) before you give a connection credentials that can spend money.
Machine creation is **experimental**. Amazon EC2 has run against a live account, in one region. The DigitalOcean and
Hetzner Cloud drivers were tested only against a simulation of the API of each provider. The dashboard marks them
**Experimental**.
:::

## How a connection for machines works

- **It belongs to your organization, never to a project.** A project must not spend money on machines. Geass refuses a pool
  or a server that names a connection of a project.
- **Only an admin can use it.** Only an admin can make, change, and remove a connection, list the sizes of a cloud,
  and make a pool or a server. A viewer can see the name of the connection, its cloud, whether it works, and what uses
  it. A viewer never sees its credentials or its cloud account.
- **It is for servers.** An AWS connection for machines can also be for buckets and databases, but keep them separate.
  An AWS connection for buckets must belong to a project, and a connection for machines must not. See
  [Amazon EC2](#amazon-ec2).
- **Geass never shows the credentials again.** To replace a credential, enter it again.
- **Geass asks the cloud whether it accepts the credentials.** Geass asks immediately, then every 15 minutes, and
  every 2 minutes while the connection does not work. Geass also asks when you change the connection, or click
  **Verify now**.

### What the connection says about itself

The **Server clouds** list and `geass connections show NAME` show these items:

| Item | Meaning |
| --- | --- |
| Status | **Available**, **Not available** with the message of the cloud, or **Checking** before the first check. |
| Account | The account, project, or tenant that the credentials act on, as the cloud reports it. |
| Last accepted | When the cloud last accepted the credentials. |
| Credentials expire | When the credentials stop working, for the clouds that give this date. Geass warns from 14 days before. |
| Warnings | Things that work now and are likely to fail later. The section of each cloud lists its own warnings. |
| Used by | The pools and machines that use the connection. |

The check only reads from the cloud. For most clouds, the check cannot show that the credentials can **create** a
machine. The connection tells you this in a warning. So the first machine is the real test. Only Amazon EC2 can check,
with a dry run, that a launch is allowed.

## Give Geass a boundary of its own

Give Geass a project, a team, or an account that holds nothing else. Give Geass credentials
that reach only that boundary. Geass lists and deletes only the machines that have its labels. A boundary of its own
also gives you these advantages:

- The credentials cannot touch anything outside the boundary.
- Everything inside the boundary is for Geass to delete.
- You get one bill to read.

The section of each cloud names the boundary and what the driver calls. Grant exactly that, and no more.

## The clouds

| Cloud | ID | Credentials (a secret is marked) | What `region` means | Pool settings |
| --- | --- | --- | --- | --- |
| [Amazon EC2](#amazon-ec2) | `AWS` | `roleArn`, or `accessKeyId` and `secretAccessKey` (secret), `region` (optional), `sessionToken` (secret, optional), `expiresAt` (optional) | A region: `eu-north-1` | `subnetId`, `securityGroupId`, `diskGb`, `zone` |
| [DigitalOcean](#digitalocean) | `DigitalOcean` | `token` (secret) | A region slug: `fra1`. Empty lets DigitalOcean choose | `firewallId`, `vpcUuid` |
| [Hetzner Cloud](#hetzner-cloud) | `Hetzner` | `token` (secret) | A location: `fsn1`. Empty lets Hetzner choose | `firewallId`, `networkId` |
| [Your own service](#your-own-service-webhook) | `Webhook` | `url`, `token` (secret, optional) | What your service takes | Any |

The form in the dashboard has the same lists. `geass providers NAME` explains each credential and setting.

| Cloud | Spot machines | Price in the size list | Firewall that Geass makes |
| --- | --- | --- | --- |
| Amazon EC2 | Yes | No | A security group `geass-<cluster>` |
| DigitalOcean | No | Yes | A Cloud Firewall `geass-<cluster>` |
| Hetzner Cloud | No | Yes | A firewall `geass-<cluster>` |
| Webhook | Passed on | What the service says | What the service does |

"No" under spot means that the driver ignores a spot request.

## Add a connection

### In the dashboard

1. Open **Settings** → **Connectors**.
2. Under **Server clouds**, click **Configure** on the card of your cloud. If the cloud has a connection, click **Manage**, and then **Connect another**.
3. Enter a **Name**. Use lowercase letters, numbers, and hyphens. Pools and servers use the connection by that name.
4. Optional: enter a **Default region**. Geass uses it when a pool or a server names no region.
5. Enter the credentials. The form never shows a secret again after you save it.
6. For AWS, leave **Buckets** and **Databases** under **Also use for** off. Make a separate connection for buckets.
7. Click **Connect**. Geass asks the cloud whether it accepts the credentials. The card shows **Available**, or the
   message of the cloud.

Click **Manage** on the card of a cloud to see its connections. Each connection has these buttons:

- **Verify now** asks the cloud again.
- **Edit** changes the default region or replaces credentials. Enter only the credentials that change.
- **Remove** deletes the connection and its credentials.

### From the command line

```bash
geass providers Hetzner                     # what the cloud takes
geass connections add hetzner --provider Hetzner --credential-file token=./hetzner-token.txt
geass connections list
geass connections show hetzner
geass connections update hetzner --credential-file token=./new-token.txt   # rotate
geass connections verify hetzner
```

`geass connections add` makes the connection, asks the cloud immediately, and prints the answer and its warnings.
This command makes only connections for machines. See [`geass connections`](/docs/reference/cli/#geass-connections).

Do not put a secret on the command line. The shell history and the process list keep it. Give a secret in one of
these ways:

- From a file, with `--credential-file KEY=PATH`. The value `-` reads standard input.
- In the environment, as `GEASS_CREDENTIAL_` followed by the key in capitals, with an underscore before each capital
  in the key. For example, `GEASS_CREDENTIAL_ACCESS_KEY_ID`.

A key of several lines must come from a file. If a required secret is missing and a person is at the keyboard, the
command asks for it.

## Choose a region and a size

In the dashboard, the pool form lists the sizes of the selected region in **Machine size**. From the command line,
run this command:

```bash
geass sizes --connection hetzner --region fsn1 --min-vcpus 2 --min-memory 4 --limit 10
```

The list shows the cheapest size first. When the cloud gives no price, the smallest size is first. Each size shows its
processors, memory, disk, architecture, and price for an hour in the currency of the cloud.

A server with 4 GiB keeps about 250m CPU and 1.1 GiB of memory for the system. A larger server keeps more. A size under
2 vCPU and 4 GiB leaves little for your services. A server of one architecture (`amd64` or `arm64`) runs only images
built for that architecture.

## Amazon EC2

**Boundary.** An IAM user that only Geass uses. Put the user in an AWS account that holds nothing that you cannot
lose, or limit the user with conditions. Keep this key separate from the key that you use for buckets. The key that
creates buckets and IAM users must not also launch instances.

**What the driver calls.** The driver makes these calls:

- `sts:GetCallerIdentity`, which needs no permission.
- `DescribeInstances`, `DescribeInstanceTypes`, `DescribeImages`, `DescribeSubnets`, and `DescribeSecurityGroups`.
- `RunInstances`, and a dry run of it to check that the key can launch.
- `CreateTags`, through the tags that it puts on a launch.
- `TerminateInstances`.
- `CreateSecurityGroup`, `AuthorizeSecurityGroupIngress`, and `RevokeSecurityGroupIngress`, for the security group
  that it makes.
- `DescribeAvailabilityZones`, `DescribeVpcs`, `ModifyAvailabilityZoneGroup`, and `CreateSubnet`, only for a machine
  with the **Zone** setting. See [Local Zones](#local-zones).

A launch tags the instance and its volume with `geass-managed=true`, `geass-cluster`, `geass-pool`, and `geass-node`.

```json title="geass-compute-policy.json"
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ReadWhatGeassChoosesFrom",
      "Effect": "Allow",
      "Action": [
        "ec2:DescribeInstances",
        "ec2:DescribeInstanceTypes",
        "ec2:DescribeImages",
        "ec2:DescribeSubnets",
        "ec2:DescribeSecurityGroups"
      ],
      "Resource": "*"
    },
    {
      "Sid": "LaunchOnlyInstancesTaggedGeassManaged",
      "Effect": "Allow",
      "Action": "ec2:RunInstances",
      "Resource": "arn:aws:ec2:*:*:instance/*",
      "Condition": { "StringEquals": { "aws:RequestTag/geass-managed": "true" } }
    },
    {
      "Sid": "LaunchUsingTheseResources",
      "Effect": "Allow",
      "Action": "ec2:RunInstances",
      "Resource": [
        "arn:aws:ec2:*::image/*",
        "arn:aws:ec2:*:*:subnet/*",
        "arn:aws:ec2:*:*:security-group/*",
        "arn:aws:ec2:*:*:network-interface/*",
        "arn:aws:ec2:*:*:volume/*"
      ]
    },
    {
      "Sid": "TagWhatALaunchCreates",
      "Effect": "Allow",
      "Action": "ec2:CreateTags",
      "Resource": ["arn:aws:ec2:*:*:instance/*", "arn:aws:ec2:*:*:volume/*"],
      "Condition": { "StringEquals": { "ec2:CreateAction": "RunInstances" } }
    },
    {
      "Sid": "TerminateOnlyWhatCarriesTheTag",
      "Effect": "Allow",
      "Action": "ec2:TerminateInstances",
      "Resource": "arn:aws:ec2:*:*:instance/*",
      "Condition": { "StringEquals": { "aws:ResourceTag/geass-managed": "true" } }
    },
    {
      "Sid": "MakeTheClustersSecurityGroup",
      "Effect": "Allow",
      "Action": "ec2:CreateSecurityGroup",
      "Resource": ["arn:aws:ec2:*:*:security-group/*", "arn:aws:ec2:*:*:vpc/*"]
    },
    {
      "Sid": "TagTheSecurityGroup",
      "Effect": "Allow",
      "Action": "ec2:CreateTags",
      "Resource": "arn:aws:ec2:*:*:security-group/*",
      "Condition": { "StringEquals": { "ec2:CreateAction": "CreateSecurityGroup" } }
    },
    {
      "Sid": "ChangeTheRulesOfGroupsGeassMade",
      "Effect": "Allow",
      "Action": ["ec2:AuthorizeSecurityGroupIngress", "ec2:RevokeSecurityGroupIngress"],
      "Resource": "arn:aws:ec2:*:*:security-group/*",
      "Condition": { "StringEquals": { "aws:ResourceTag/geass-managed": "true" } }
    }
  ]
}
```

Notes on the policy:

- `Describe` calls in EC2 take no resource-level conditions, so they use `"Resource": "*"`. Geass filters each list
  by tag.
- To limit the key to the regions that you use, add one more statement. Do not add a condition to every statement.
  An inline user policy can hold only 2,048 bytes, and the policy is already 1,708 bytes without spaces.

  ```json
  {
    "Sid": "OnlyInEuNorth1",
    "Effect": "Deny",
    "Action": "ec2:*",
    "Resource": "*",
    "Condition": { "StringNotEquals": { "aws:RequestedRegion": "eu-north-1" } }
  }
  ```

- For spot machines, the account also needs the Spot service-linked role that AWS requires. This policy does not
  cover it. If AWS refuses a spot launch, the error names the missing action.
- This policy, with the region guard, ran against a live account in `eu-north-1`.
  A call that the policy refuses shows as the message of the machine, and names the action. A service control policy
  of an AWS organization can also refuse a launch. The message then names that policy.

**Region and sizes.** An AWS region, for example `eu-north-1`. Geass uses the region of the pool, then the default of
the connection, then `us-east-1`. Sizes are current-generation instance types with 1 to 32 vCPUs, not bare metal. EC2
gives no prices, so the list shows the smallest size first.

**Settings.** These are the settings:

- `subnetId` launches into that subnet. The subnet must give instances a public address, or the pool must use private
  addresses. Without `subnetId`, Geass uses a subnet of the default VPC.
- `securityGroupId` uses a group that you made, as it is, instead of the group that Geass makes.
- `diskGb` sets the root disk. The default is 30, and the minimum is 8.

**Worth knowing.**

- Geass makes the security group `geass-<cluster>` one time, in the VPC of the subnet. The group lets in tcp 22 and
  10250 from the addresses of your servers and of Geass. Geass does not change rules on other ports.
- Instances accept only IMDSv2 with one network hop. So your services cannot read the credentials of the instance.
- Geass launches burstable instances (the `t` families) with standard credits. The AWS default, unlimited, can bill
  more than the hourly price.
- The image is the newest Canonical Ubuntu 24.04 for the architecture of the instance type.
- EC2 deletes the root volume and the public address with the instance.

### Local Zones

A Local Zone puts a machine in a city away from the region, such as Lagos (`af-south-1-los-1a`) for the Africa (Cape
Town) Region. To use one, set **Zone** on the server or the pool. Geass then does these things:

1. It turns on the zone group, if the zone is off.
2. It makes a `/20` subnet in the zone in the default VPC, tagged `geass-managed=true`. It uses that subnet for later
   machines in the zone. Geass does not delete the subnet. A subnet costs nothing.
3. It gives the machine a `gp2` disk, because Local Zones do not sell `gp3`.

A Local Zone sells fewer instance types than its region. Lagos sells `t3.medium`, `t3.xlarge`, `m5.xlarge`,
`c5.2xlarge`, and larger `m5`, `r5`, `c5`, and `g4dn` sizes. Prices are higher than in the region.

Lagos belongs to the Africa (Cape Town) Region, which an AWS account must turn on before use. **Create on AWS** turns it
on with the role from the Geass stack, if it is off. This takes a few minutes, and sometimes several hours. The page
shows the progress and then creates the server.

Geass cannot turn on the Region in these cases:

- The role comes from a Geass stack made before Geass turned on Regions. Update the stack with the new template.
- A policy of your AWS organization prevents it.

In these cases, turn on the Region yourself:

1. In the AWS console, click your account name, and then click **Account**.
2. In **AWS Regions**, select **Africa (Cape Town)**, and then click **Enable**.
3. When the status is **Enabled**, click **Create server** in Geass again.

A key of an IAM user does not turn on Regions. Turn on the Region yourself before you add a server there.

A key of an IAM user needs one more policy for a Local Zone. Attach it as a managed policy, because the inline policies
of a user can hold only 2,048 characters:

```json title="geass-local-zone-policy.json"
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ReadZones",
      "Effect": "Allow",
      "Action": ["ec2:DescribeAvailabilityZones", "ec2:DescribeVpcs"],
      "Resource": "*"
    },
    { "Sid": "TurnOnLocalZones", "Effect": "Allow", "Action": "ec2:ModifyAvailabilityZoneGroup", "Resource": "*" },
    { "Sid": "MakeSubnetsInTheDefaultVPC", "Effect": "Allow", "Action": "ec2:CreateSubnet", "Resource": "arn:aws:ec2:*:*:vpc/*" },
    {
      "Sid": "MakeOnlySubnetsTaggedGeassManaged",
      "Effect": "Allow",
      "Action": "ec2:CreateSubnet",
      "Resource": "arn:aws:ec2:*:*:subnet/*",
      "Condition": { "StringEquals": { "aws:RequestTag/geass-managed": "true" } }
    },
    {
      "Sid": "TagTheSubnet",
      "Effect": "Allow",
      "Action": "ec2:CreateTags",
      "Resource": "arn:aws:ec2:*:*:subnet/*",
      "Condition": { "StringEquals": { "ec2:CreateAction": "CreateSubnet" } }
    }
  ]
}
```

The role that the Geass stack makes already has these permissions. It can also turn on the Africa (Cape Town) Region,
and no other Region.

### A role that Geass assumes

The connection can hold only `roleArn`, the ARN of a role in your account. Geass then gets credentials for the role
when it needs them, and renews them before they expire. The role must trust the AWS account of Geass, with your
organization's external ID. The **Create on AWS** step in the console makes such a role. See
[Create the server in your AWS account](/docs/getting-started/add-servers/#create-the-server-in-your-aws-account).

### Temporary credentials

Instead of the key of an IAM user, the connection can hold the credentials that `sts:AssumeRole` returns:

- An access key ID that starts with `ASIA`.
- A secret access key.
- A **session token**. Put it in the optional secret `sessionToken`.

The role needs the permissions of the policy earlier on this page. Only a connection for machines takes a session
token. A connection for [buckets and backups](/docs/guides/connectors/aws/) takes only the key of an IAM user.

Temporary credentials expire, by default after an hour. The system that issues them must replace them before then.
Replace the key, the secret, and the token together, in one request. To show when the credentials expire, also send
`expiresAt`, an RFC 3339 time:

```bash title="Replace temporary credentials"
curl -fsS -X PATCH https://geass.example.com/api/v1/connections/aws-compute \
  -H "Authorization: Bearer $GEASS_TOKEN" -H "Content-Type: application/json" \
  -d '{"accessKeyId": "ASIA...", "secretAccessKey": "...", "sessionToken": "...", "expiresAt": "2026-10-22T14:30:00Z"}'
```

`geass connections update aws-compute --credential-file KEY=PATH` does the same. Give one `--credential-file` for each
key.

- **Geass uses new credentials immediately.** The next machine that Geass makes, reads, or deletes uses them, and
  nothing restarts. The status of the connection refreshes at the next check, within 15 minutes. To refresh it now,
  click **Verify now**.
- **Credentials that expire before new ones arrive** make AWS answer `ExpiredToken`. The connection is then not
  available. A machine waits to be made or deleted, and continues when new credentials arrive. Geass does not replace
  a running server in the meantime. A machine that Geass cannot delete continues to bill.
- **AWS does not say when credentials end.** Geass shows an expiry only if you send `expiresAt`. With a session token,
  Geass gives no "expires in N days" warning, because hourly credentials would show it all the time.
- **You cannot clear a key or a token through the API.** A field that you leave out or send empty keeps its value. To
  go back to the key of an IAM user, make a new connection.

## DigitalOcean

**Boundary.** A team that only Geass uses.

**Credentials.** A personal access token with these custom scopes:

- `droplet` (create, read, delete).
- `tag` (create, read).
- `firewall` (create, read, update).
- `image:read`, `vpc:read`, `sizes:read`, and `regions:read`.

A full-access token also works. To let Geass show the Droplet limit and the status of the account, add `account:read`.

**Region and sizes.** A region slug: `nyc1`, `nyc3`, `sfo3`, `tor1`, `ams3`, `lon1`, `fra1`, `sgp1`, `blr1`, or
`syd1`. Empty lets DigitalOcean choose. Sizes are Droplet slugs, for example `s-2vcpu-4gb`, all `amd64`. Geass leaves
out GPU sizes.

**Settings.** `firewallId` attaches each machine to your own Cloud Firewall, by its UUID. Geass changes nothing in that
firewall. `vpcUuid` creates the machine in that VPC instead of the default VPC of the region.

**Worth knowing.**

- DigitalOcean limits the number of Droplets in an account. The connection warns when the account is at its limit.
  Before you set a large maximum on a pool, ask DigitalOcean to raise the limit.
- Geass makes one Cloud Firewall, `geass-<cluster>`, aimed at a tag. So the firewall covers a machine
  from its first moment. The firewall allows all outgoing traffic.
- When Geass deletes a Droplet, nothing else is left to bill.
- The check cannot see the scopes of a token. A token without `droplet:create`, `tag:create`, or `firewall:create`
  passes the check, and fails at the first machine.

## Hetzner Cloud

**Boundary.** A Hetzner Cloud project that only Geass uses. A token belongs to one project, so it cannot touch
anything outside that project.

**Credentials.** An API token with **Read & Write** permission. To make the token, go to **Project** → **Security** →
**API tokens**.

**Region and sizes.** A location: `fsn1`, `nbg1`, `hel1` (Europe), `ash`, `hil` (US), or `sin` (Singapore). Empty lets
Hetzner choose. Sizes are server types, for example `cx23`, with the price for each location.

**Settings.** `firewallId` uses your own firewall instead of the firewall that Geass makes. `networkId` also attaches
the machine to that private network.

**Worth knowing.**

- A read-only token passes the check, and fails at the first machine. The connection warns about this.
- Geass makes the firewall `geass-<cluster>` one time. It lets in tcp 22 and 10250 from the addresses of your servers
  and of Geass. The firewall drops all other incoming traffic.
- The machine gets a public IPv4 address and no IPv6 address. Hetzner releases the address when Geass deletes the
  server.

## Your own service (webhook)

Use a webhook for a provider that Geass has no driver for. For example, a hosting company with its own API, a
hypervisor, or a script that powers on a spare server. You run an HTTP service, and Geass calls it.

**Credentials.** You need these values:

- `url`: the address under which Geass calls `/machines`, for example `https://machines.example.com/geass`.
- An optional bearer token. Geass sends it as `Authorization: Bearer <token>` with every request.

Geass refuses an address that is not `http` or `https`, and any link-local address, also through DNS or a redirect.
Loopback and private addresses are allowed. Geass does not use a proxy for the service. Every body is JSON.

**The contract.**

| Request | What your service does |
| --- | --- |
| `POST /machines` | Create a machine from the request body, and answer 200, 201, or 202 with the machine. It must be idempotent on `name`: a second request with the same name returns the machine that exists. |
| `GET /machines/{id}` | Return the machine, or 404 when it does not exist. |
| `GET /machines?cluster=<id>&pool=<name>` | Return `{"machines": [...]}`, only the machines made for that `cluster`, and that `pool` when given. |
| `DELETE /machines/{id}` | Delete the machine and what only it used. 404 and any 2xx both mean that it is gone. |
| `GET /sizes?region=` | Optional. Return `{"sizes": [{"id", "vcpus", "memoryMiB", "diskGB", "hourlyPrice", "currency", "arch"}]}`. Without it, the size list is empty, and Geass passes on the size of the pool as it is. |
| `GET /verify` | Optional. Return `{"account": "...", "warnings": [...], "expiresAt": "RFC 3339"}`. |

The create request has these fields: `name`, `region`, `size`, `image`, `userData` (the cloud-init document),
`authorizedKeys`, `labels`, `spot`, `settings` (every setting of the pool), `controlPlaneCIDRs`, `multiSite`, and
`privateAddress`.

A machine is `{"id", "name", "state", "publicIPv4", "privateIPv4", "region", "size", "labels", "createdAt"}`. The
`state` is one of `pending`, `running`, `stopped`, `terminating`, and `gone`.

Your service must store `labels` and return them, because Geass finds its machines by them. Your service must also
apply `userData`, so that the machine starts with the login of Geass.

Geass treats `401` and `403` as refused credentials, and `429` as a request to slow down. Geass retries any other
failure. There is no answer for "no capacity" or "over quota".

## What Geass makes at the cloud

For each machine, Geass makes these things:

- **A bare Ubuntu server** with a public IPv4 address and one login. The login is the user `geass`, with passwordless
  `sudo` and the SSH key that Geass made for your servers. The machine gets only the public half of that key. Geass never puts the join
  token in the setup of the machine.
- **Labels**: `geass-managed=true`, `geass-cluster`, `geass-pool`, and `geass-node`. Geass finds its machines by these
  labels. The labels also stop Geass from touching the machines of another organization in the same account.
- **A firewall**, for each cloud that has an API for one. The firewall lets in tcp 22 and 10250 from the addresses of
  your servers and of Geass. Geass never edits a firewall that you name in the settings of a pool.
- **Nothing else that bills.** Geass makes no snapshots or backups. The disk and the address of a machine are deleted
  with it.

## Prices and billing

The size list shows a price for an hour where the API of the cloud gives one. Amazon EC2 gives no price. The price is the list price of the machine, in the currency of the cloud, without tax.
The price does not include public IPv4 addresses, traffic, disks billed on their own line, or other charges.

The estimated cost of a pool multiplies the price by the number of machines in the pool.

Some clouds bill each started hour. So a machine removed after ten minutes costs a full hour. Read the terms of your
provider. If the cloud bills each started hour, set **Keep every node at least** to 55 minutes on the pool. See
[Server pools](/docs/guides/node-pools/#cost).

## How far to trust it

**Amazon EC2 has run against a live account,** on 19 October 2026, in `eu-north-1`, with the key of an IAM user under
the policy on this page. These things worked:

- The connection check, the size list, and repeated create and delete calls.
- A real pool. It made two machines under load, joined them in about 50 seconds, and ran services on them.
  About 90 seconds after the load went, the pool removed both machines, and the firewall rules that Geass had opened.
- A pool with a minimum of one machine. Geass replaced a machine that was terminated outside Geass in about 70
  seconds.
- A request over the vCPU limit of the account. The machine waited with the problem `Quota` and the message of AWS.
- Three refused launches in a row paused the pool.
- A single server added from the dashboard, and removed again.
- The real sizes in the pool form of the dashboard.
- Temporary credentials with a session token, renewed before they expired.

These things did **not** run, even at Amazon:

- Spot machines. A service control policy of the test organization denied the launch.
- Private addresses, and a subnet or security group of your own.
- Fallback sizes and regions.
- The removal of machines that no server owns.
- Regions other than `eu-north-1`, and Arm sizes.
- Servers across two clouds.
- A run longer than a few hours.

**The DigitalOcean and Hetzner Cloud drivers have not run against a live account.** Each was written from the
official API documentation of the provider, and tested against a simulation of that API. In practice, this means:

- A provider can answer in a way that its documentation does not describe. It can also have a quota, a permission, or
  an image that the simulation does not know.
- For most clouds, a connection can show **Available**, and the first machine can still fail. A pool stops after
  three failed machines in a row, which limits the cost.
- The permissions on this page for every cloud except Amazon EC2 come from the calls of the driver. A call that a role
  refuses shows as the message of the machine.

To try a cloud safely, do these steps:

1. Use a cloud project or account of its own.
2. Make a pool with a minimum and a maximum of 1 machine.
3. Watch the pool on the **Pools** page, or with `geass pools show`.
4. Delete the pool.
5. In the console of the cloud, make sure that nothing is left.
6. Then increase the numbers.

If something behaves differently from this page, contact support at [rungeass.com](https://rungeass.com).

## Troubleshooting

**The connection is not available.** Read its message on the card, or with `geass connections show NAME`. The message
comes from the cloud. These are the usual causes:

- A mistyped or revoked key.
- An expired credential.
- A token without the correct scope or permission.
- A project or team that does not exist, or that the credentials cannot see.

**The connection is available, and the first machine fails.** The check could not test creation. Read the message of
the machine on the pool page, or with `geass pools show NAME`. The message has the error of the cloud. Compare the
credentials with the section of that cloud on this page.

**The connection says a credential is missing.** The message names the missing field. Click **Edit**, and enter the
credential again.

**A pool says that the connection "is not for compute".** The connection is not for servers. An AWS connection made
for buckets never creates machines. Make a connection under **Server clouds**.

**A pool says that the connection "belongs to project ...".** A connection for machines cannot belong to a project.
Make a connection under **Server clouds**.

**The cloud has no capacity, or the account is at a limit.** The machine waits, and its message names the problem.
The pool then tries its fallback size and region. See
[Server pools](/docs/guides/node-pools/#fallback-sizes-and-regions). For a limit, ask the cloud to raise it, or delete
machines that you do not use.

**You cannot remove the connection.** A pool or a machine uses it. Geass refuses, so that those machines can still be
deleted at the cloud. Delete the pool or the machines first.

**Machines are left at the cloud.** See [Machines that no server owns](/docs/guides/node-pools/#machines-that-no-server-owns), and
delete the machines in the console of the cloud. When you remove a connection, Geass does not revoke its credentials
at the cloud. Revoke them at the cloud too.

## Related

- [Server pools and autoscaling](/docs/guides/node-pools/)
- [Connect a server](/docs/getting-started/add-servers/)
- [Cloud connectors](/docs/guides/connectors/)
- [Connect AWS](/docs/guides/connectors/aws/) (buckets and backups)
- [Security](/docs/operations/security/)
