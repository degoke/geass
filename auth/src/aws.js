// Customers' AWS accounts: Geass assumes a role that a customer makes with Geass's CloudFormation template. geass-auth
// holds Geass's own key, so no customer's operator sees it, and it adds the organization's external ID itself.
import { createHash, createHmac } from "node:crypto";

// A regional endpoint: credentials from the global one do not work in regions that an account turns on, such as
// af-south-1 for Lagos.
const STS = "https://sts.us-east-1.amazonaws.com";
const ACCOUNT = "https://account.us-east-1.amazonaws.com";

// The Regions that an AWS account must turn on before use. Geass turns them on with the customer's role.
const OPT_IN_REGIONS = new Set([
  "af-south-1", "ap-east-1", "ap-east-2", "ap-south-2", "ap-southeast-3", "ap-southeast-4", "ap-southeast-5",
  "ap-southeast-6", "ap-southeast-7", "ca-west-1", "eu-central-2", "eu-south-1", "eu-south-2", "il-central-1",
  "me-central-1", "me-south-1", "mx-central-1",
]);
export const isOptInRegion = (region) => OPT_IN_REGIONS.has(region);
const ROLE_ARN = /^arn:aws:iam::\d{12}:role\/[\w+=,.@/-]{1,512}$/;

/** awsFrom is Geass's AWS settings from the environment, or null when they are not set. */
export function awsFrom(env) {
  if (!env.AWS_ACCESS_KEY_ID || !env.AWS_SECRET_ACCESS_KEY) return null;
  return {
    accessKeyId: env.AWS_ACCESS_KEY_ID, secretAccessKey: env.AWS_SECRET_ACCESS_KEY,
    templateURL: env.AWS_TEMPLATE_URL || "", endpoint: env.AWS_STS_ENDPOINT || STS,
    accountEndpoint: env.AWS_ACCOUNT_ENDPOINT || ACCOUNT,
  };
}

/** externalIdFor is the organization's external ID. It is made from the internal token, so it needs no table. */
export function externalIdFor(internalToken, organizationId) {
  return createHmac("sha256", internalToken).update("aws-external-id:" + organizationId).digest("hex").slice(0, 32);
}

export const isRoleARN = (value) => typeof value === "string" && ROLE_ARN.test(value);

const sha256 = (data) => createHash("sha256").update(data).digest("hex");
const hmac = (key, data) => createHmac("sha256", key).update(data).digest();

// post signs a POST with Signature Version 4, in us-east-1, and sends it.
async function post(credentials, service, url, type, body, now = new Date()) {
  const amzDate = now.toISOString().replace(/[-:]/g, "").replace(/\.\d{3}/, "");
  const day = amzDate.slice(0, 8);
  const scope = `${day}/us-east-1/${service}/aws4_request`;
  const headers = { "content-type": type, host: url.host, "x-amz-date": amzDate };
  if (credentials.sessionToken) headers["x-amz-security-token"] = credentials.sessionToken;
  const names = Object.keys(headers).sort();
  const canonical = ["POST", url.pathname, "", ...names.map((name) => `${name}:${headers[name]}`), "", names.join(";"), sha256(body)].join("\n");
  const toSign = ["AWS4-HMAC-SHA256", amzDate, scope, sha256(canonical)].join("\n");
  const key = hmac(hmac(hmac(hmac("AWS4" + credentials.secretAccessKey, day), "us-east-1"), service), "aws4_request");
  const signature = createHmac("sha256", key).update(toSign).digest("hex");
  delete headers.host;
  headers.authorization = `AWS4-HMAC-SHA256 Credential=${credentials.accessKeyId}/${scope}, SignedHeaders=${names.join(";")}, Signature=${signature}`;
  return fetch(url, { method: "POST", headers, body, signal: AbortSignal.timeout(15_000) });
}

// call sends an STS request with Geass's key and returns the XML answer.
async function call(aws, params) {
  const body = new URLSearchParams({ ...params, Version: "2011-06-15" }).toString();
  const res = await post(aws, "sts", new URL(aws.endpoint), "application/x-www-form-urlencoded; charset=utf-8", body);
  const xml = await res.text();
  if (!res.ok) {
    const error = new Error(tag(xml, "Message") || `STS answered ${res.status}`);
    error.code = tag(xml, "Code");
    throw error;
  }
  return xml;
}

const tag = (xml, name) => xml.match(new RegExp(`<${name}>([^<]*)</${name}>`))?.[1] ?? "";

let account = null;

/** accountOf is Geass's AWS account, which a customer's role trusts. */
export async function accountOf(aws) {
  account ??= call(aws, { Action: "GetCallerIdentity" }).then((xml) => tag(xml, "Account")).catch((error) => {
    account = null;
    throw error;
  });
  return account;
}

/** assumeRole gets temporary credentials for a customer's role, for one hour. */
export async function assumeRole(aws, { roleArn, externalId, sessionName }) {
  const xml = await call(aws, {
    Action: "AssumeRole", RoleArn: roleArn, ExternalId: externalId, RoleSessionName: sessionName, DurationSeconds: "3600",
  });
  return {
    accessKeyId: tag(xml, "AccessKeyId"), secretAccessKey: tag(xml, "SecretAccessKey"),
    sessionToken: tag(xml, "SessionToken"), expiration: tag(xml, "Expiration"),
  };
}

// accountCall sends an AWS Account Management request with a customer's credentials.
async function accountCall(aws, credentials, path, input) {
  const res = await post(credentials, "account", new URL(path, aws.accountEndpoint), "application/json", JSON.stringify(input));
  const text = await res.text();
  if (!res.ok) {
    const answer = JSON.parse(text || "{}");
    const error = new Error(answer.message || answer.Message || `AWS answered ${res.status}`);
    error.code = res.headers.get("x-amzn-errortype")?.split(":")[0] || String(answer.__type || "").split("#").pop();
    throw error;
  }
  return text ? JSON.parse(text) : {};
}

/** regionStatus is ENABLED, ENABLING, DISABLING, DISABLED, or ENABLED_BY_DEFAULT for a Region of a customer's account. */
export async function regionStatus(aws, credentials, region) {
  return (await accountCall(aws, credentials, "/getRegionOptStatus", { RegionName: region })).RegionOptStatus;
}

/** enableRegion starts turning on a Region. It takes a few minutes, and sometimes several hours. */
export async function enableRegion(aws, credentials, region) {
  await accountCall(aws, credentials, "/enableRegion", { RegionName: region });
}

// templateRegion is the Region in the S3 address of the template. An address without one is of us-east-1.
const templateRegion = (templateURL) =>
  new URL(templateURL).hostname.match(/(?:^|\.)s3[.-](?:dualstack\.)?([a-z]{2}(?:-[a-z]+)+-\d)\.amazonaws\.com$/)?.[1] ?? "us-east-1";

/**
 * launchURL opens the CloudFormation page that makes the role, with Geass's account and the external ID filled in. The
 * page opens in the template's Region: a policy of the customer's organization can deny the others. The role works in
 * every Region.
 */
export function launchURL(templateURL, accountId, externalId) {
  if (!templateURL) return null;
  const query = new URLSearchParams({
    templateURL, stackName: "geass", param_GeassAccountId: accountId, param_ExternalId: externalId,
  });
  const region = templateRegion(templateURL);
  return `https://${region}.console.aws.amazon.com/cloudformation/home?region=${region}#/stacks/quickcreate?${query}`;
}

// The policy is the one in the AWS connector documentation: Geass launches only instances it tags geass-managed=true,
// and terminates and changes only what carries the tag.
export const roleTemplate = `AWSTemplateFormatVersion: "2010-09-09"
Description: Lets Geass create servers in this account. Geass launches, tags, and terminates only instances tagged geass-managed=true.
Parameters:
  GeassAccountId:
    Type: String
    AllowedPattern: "\\\\d{12}"
    Description: The AWS account of Geass.
  ExternalId:
    Type: String
    MinLength: 16
    Description: Your organization's external ID, from the Geass console.
Resources:
  GeassRole:
    Type: AWS::IAM::Role
    Properties:
      MaxSessionDuration: 3600
      AssumeRolePolicyDocument:
        Version: "2012-10-17"
        Statement:
          - Effect: Allow
            Principal:
              AWS: !Sub "arn:aws:iam::\${GeassAccountId}:root"
            Action: sts:AssumeRole
            Condition:
              StringEquals:
                sts:ExternalId: !Ref ExternalId
      Policies:
        - PolicyName: geass-servers
          PolicyDocument:
            Version: "2012-10-17"
            Statement:
              - Sid: ReadWhatGeassChoosesFrom
                Effect: Allow
                Action:
                  - ec2:DescribeInstances
                  - ec2:DescribeInstanceTypes
                  - ec2:DescribeImages
                  - ec2:DescribeSubnets
                  - ec2:DescribeSecurityGroups
                  - ec2:DescribeAvailabilityZones
                  - ec2:DescribeVpcs
                Resource: "*"
              - Sid: TurnOnTheRegionsThatGeassOffers
                Effect: Allow
                Action:
                  - account:GetRegionOptStatus
                  - account:EnableRegion
                Resource:
                  - !Sub "arn:\${AWS::Partition}:account::\${AWS::AccountId}:account"
                  - !Sub "arn:\${AWS::Partition}:account::*:account/o-*/\${AWS::AccountId}"
                Condition:
                  StringEquals:
                    account:TargetRegion: af-south-1
              - Sid: TurnOnLocalZones
                Effect: Allow
                Action: ec2:ModifyAvailabilityZoneGroup
                Resource: "*"
              - Sid: MakeSubnetsInTheDefaultVPC
                Effect: Allow
                Action: ec2:CreateSubnet
                Resource: arn:aws:ec2:*:*:vpc/*
              - Sid: MakeOnlySubnetsTaggedGeassManaged
                Effect: Allow
                Action: ec2:CreateSubnet
                Resource: arn:aws:ec2:*:*:subnet/*
                Condition:
                  StringEquals:
                    aws:RequestTag/geass-managed: "true"
              - Sid: LaunchOnlyInstancesTaggedGeassManaged
                Effect: Allow
                Action: ec2:RunInstances
                Resource: arn:aws:ec2:*:*:instance/*
                Condition:
                  StringEquals:
                    aws:RequestTag/geass-managed: "true"
              - Sid: LaunchUsingTheseResources
                Effect: Allow
                Action: ec2:RunInstances
                Resource:
                  - arn:aws:ec2:*::image/*
                  - arn:aws:ec2:*:*:subnet/*
                  - arn:aws:ec2:*:*:security-group/*
                  - arn:aws:ec2:*:*:network-interface/*
                  - arn:aws:ec2:*:*:volume/*
              - Sid: TagWhatALaunchCreates
                Effect: Allow
                Action: ec2:CreateTags
                Resource:
                  - arn:aws:ec2:*:*:instance/*
                  - arn:aws:ec2:*:*:volume/*
                Condition:
                  StringEquals:
                    ec2:CreateAction: RunInstances
              - Sid: TerminateOnlyWhatCarriesTheTag
                Effect: Allow
                Action: ec2:TerminateInstances
                Resource: arn:aws:ec2:*:*:instance/*
                Condition:
                  StringEquals:
                    aws:ResourceTag/geass-managed: "true"
              - Sid: MakeTheClustersSecurityGroup
                Effect: Allow
                Action: ec2:CreateSecurityGroup
                Resource:
                  - arn:aws:ec2:*:*:security-group/*
                  - arn:aws:ec2:*:*:vpc/*
              - Sid: TagTheSecurityGroup
                Effect: Allow
                Action: ec2:CreateTags
                Resource: arn:aws:ec2:*:*:security-group/*
                Condition:
                  StringEquals:
                    ec2:CreateAction: CreateSecurityGroup
              - Sid: TagTheSubnet
                Effect: Allow
                Action: ec2:CreateTags
                Resource: arn:aws:ec2:*:*:subnet/*
                Condition:
                  StringEquals:
                    ec2:CreateAction: CreateSubnet
              - Sid: ChangeTheRulesOfGroupsGeassMade
                Effect: Allow
                Action:
                  - ec2:AuthorizeSecurityGroupIngress
                  - ec2:RevokeSecurityGroupIngress
                Resource: arn:aws:ec2:*:*:security-group/*
                Condition:
                  StringEquals:
                    aws:ResourceTag/geass-managed: "true"
Outputs:
  RoleArn:
    Description: Paste this into the Geass console.
    Value: !GetAtt GeassRole.Arn
`;
