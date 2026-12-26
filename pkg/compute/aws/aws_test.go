package aws

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/degoke/geass/pkg/compute"
)

type fakeInstance struct {
	id, name, state, itype, az string
	tags                       map[string]string
}

// fakeEC2 is the part of the EC2 Query API Geass uses, in memory. Every request must carry a SigV4 signature that is
// right for the key the fake knows, and a request with an X-Amz-* header that the signature leaves out is refused, as
// AWS refuses it.
type fakeEC2 struct {
	t         *testing.T
	instances []*fakeInstance
	groups    map[string]map[string]any // id -> {name, rules []permission}
	launches  []url.Values
	calls     []string
	seq       int
	// fail makes the next call of an action fail with a code.
	fail         map[string]string
	pageSize     int
	descriptions []string
	arch         string
	dryRunResult string
	// wantToken, when set, is the session token that every request must carry: AWS refuses temporary credentials sent
	// without theirs, or with another.
	wantToken string
	// seen records how each request was signed.
	seen []signedCall
	// zones are the region's zones by name, and subnets its subnets in the default VPC vpc-1.
	zones   map[string]*zone
	subnets []fakeSubnet
}

type fakeSubnet struct{ id, zone, cidr string }

// signedCall is what a request said about how it was signed.
type signedCall struct {
	action, token, signedHeaders string
}

func newFakeEC2(t *testing.T) (*fakeEC2, *Provider) {
	f, base := newFakeEC2Server(t)
	return f, New("AKIDEXAMPLE", "secret", "eu-north-1", compute.Options{BaseURL: base})
}

// newFakeEC2Server starts the fake and gives its address, for a test that builds the provider its own way.
func newFakeEC2Server(t *testing.T) (*fakeEC2, string) {
	f := &fakeEC2{t: t, groups: map[string]map[string]any{}, fail: map[string]string{}, arch: "x86_64", dryRunResult: "DryRunOperation",
		zones: map[string]*zone{
			"eu-north-1a":       {Name: "eu-north-1a", Type: "availability-zone", Group: "eu-north-1", OptIn: "opt-in-not-required"},
			"eu-north-1-los-1a": {Name: "eu-north-1-los-1a", Type: "local-zone", Group: "eu-north-1-los-1", OptIn: "not-opted-in"},
		},
		subnets: []fakeSubnet{{"subnet-a", "eu-north-1a", "172.31.0.0/20"}, {"subnet-b", "eu-north-1b", "172.31.16.0/20"}, {"subnet-c", "eu-north-1c", "172.31.32.0/20"}},
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// authorizationParts reads the Credential, SignedHeaders and Signature of a SigV4 Authorization header, or nil.
func authorizationParts(r *http.Request) map[string]string {
	auth, ok := strings.CutPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ")
	if !ok {
		return nil
	}
	parts := map[string]string{}
	for field := range strings.SplitSeq(auth, ", ") {
		if k, v, found := strings.Cut(field, "="); found {
			parts[k] = v
		}
	}
	return parts
}

// verifySigV4 checks a request's signature the way AWS does, from what the request carries, with code of its own
// that shares nothing with the signer: it rebuilds the canonical request from the headers the signature names and
// compares the result with the signature.
func verifySigV4(r *http.Request, body []byte, secret string) error {
	parts := authorizationParts(r)
	if parts == nil {
		return errors.New("not a SigV4 request")
	}
	signedHeaders := strings.Split(parts["SignedHeaders"], ";")
	for name := range r.Header {
		if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-amz-") && !slices.Contains(signedHeaders, lower) {
			return fmt.Errorf("the header %s is sent but not signed", name)
		}
	}
	payloadHash := sha256.Sum256(body)
	if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(payloadHash[:]) {
		return errors.New("the payload hash does not match the body")
	}
	var canonicalHeaders strings.Builder
	for _, name := range signedHeaders {
		value := r.Header.Get(name)
		if name == "host" {
			value = r.Host
		}
		canonicalHeaders.WriteString(name + ":" + strings.TrimSpace(value) + "\n")
	}
	canonical := strings.Join([]string{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, canonicalHeaders.String(), parts["SignedHeaders"], hex.EncodeToString(payloadHash[:])}, "\n")
	_, scope, _ := strings.Cut(parts["Credential"], "/")
	scopeParts := strings.Split(scope, "/")
	if len(scopeParts) != 4 {
		return fmt.Errorf("odd credential scope %q", scope)
	}
	hash := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", r.Header.Get("X-Amz-Date"), scope, hex.EncodeToString(hash[:])}, "\n")
	mac := func(key []byte, data string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(data))
		return h.Sum(nil)
	}
	key := mac([]byte("AWS4"+secret), scopeParts[0])
	for _, part := range scopeParts[1:] {
		key = mac(key, part)
	}
	if want := hex.EncodeToString(mac(key, toSign)); want != parts["Signature"] {
		return errors.New("the signature does not match")
	}
	return nil
}

func (f *fakeEC2) xmlError(w http.ResponseWriter, status int, code, message string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<Response><Errors><Error><Code>%s</Code><Message>%s</Message></Error></Errors><RequestID>r</RequestID></Response>`, code, message)
}

func (f *fakeEC2) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") {
		f.t.Errorf("request is not signed: %q", r.Header.Get("Authorization"))
	}
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err := verifySigV4(r, body, "secret"); err != nil {
		f.t.Errorf("a request AWS would refuse: %v", err)
		f.xmlError(w, 403, "SignatureDoesNotMatch", err.Error())
		return
	}
	_ = r.ParseForm()
	form := r.PostForm
	action := form.Get("Action")
	f.calls = append(f.calls, action)
	f.seen = append(f.seen, signedCall{action: action, token: r.Header.Get("X-Amz-Security-Token"), signedHeaders: authorizationParts(r)["SignedHeaders"]})
	if f.wantToken != "" && r.Header.Get("X-Amz-Security-Token") != f.wantToken {
		f.xmlError(w, 403, "InvalidClientTokenId", "The security token included in the request is invalid.")
		return
	}
	if code, ok := f.fail[action]; ok {
		delete(f.fail, action)
		status := 400
		if code == "RequestLimitExceeded" {
			status = 503
		}
		f.xmlError(w, status, code, "refused")
		return
	}
	if f.zoneAction(w, action, form) {
		return
	}
	switch action {
	case "GetCallerIdentity":
		// Real STS answers in JSON when the request says JSON is wanted, and in XML otherwise.
		if strings.Contains(r.Header.Get("Accept"), "json") {
			_, _ = fmt.Fprint(w, `{"GetCallerIdentityResponse":{"GetCallerIdentityResult":{"Account":"123456789012","Arn":"arn:aws:iam::123456789012:user/geass"}}}`)
			return
		}
		_, _ = fmt.Fprint(w, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account><Arn>arn:aws:iam::123456789012:user/geass</Arn></GetCallerIdentityResult></GetCallerIdentityResponse>`)
	case "DescribeInstanceTypes":
		if t := form.Get("InstanceType.1"); t != "" {
			_, _ = fmt.Fprintf(w, `<R><instanceTypeSet><item><instanceType>%s</instanceType><processorInfo><supportedArchitectures><item>%s</item></supportedArchitectures></processorInfo></item></instanceTypeSet></R>`, t, f.arch)
			return
		}
		_, _ = fmt.Fprint(w, `<R><instanceTypeSet>
<item><instanceType>t3.large</instanceType><vCpuInfo><defaultVCpus>2</defaultVCpus></vCpuInfo><memoryInfo><sizeInMiB>8192</sizeInMiB></memoryInfo><processorInfo><supportedArchitectures><item>x86_64</item></supportedArchitectures></processorInfo></item>
<item><instanceType>t3.medium</instanceType><vCpuInfo><defaultVCpus>2</defaultVCpus></vCpuInfo><memoryInfo><sizeInMiB>4096</sizeInMiB></memoryInfo><processorInfo><supportedArchitectures><item>x86_64</item></supportedArchitectures></processorInfo></item>
<item><instanceType>m7g.huge</instanceType><vCpuInfo><defaultVCpus>64</defaultVCpus></vCpuInfo><memoryInfo><sizeInMiB>1</sizeInMiB></memoryInfo></item>
</instanceTypeSet></R>`)
	case "DescribeImages":
		_, _ = fmt.Fprintf(w, `<R><imagesSet><item><imageId>ami-old</imageId><creationDate>2026-01-01T00:00:00Z</creationDate></item><item><imageId>ami-new-%s</imageId><creationDate>2026-09-01T00:00:00Z</creationDate></item></imagesSet></R>`, fmt.Sprint(strings.Contains(form.Get("Filter.1.Value.1"), "arm64")))
	case "DescribeSubnets":
		if form.Get("SubnetId.1") != "" {
			_, _ = fmt.Fprint(w, `<R><subnetSet><item><vpcId>vpc-1</vpcId></item></subnetSet></R>`)
			return
		}
		var items strings.Builder
		for _, s := range f.subnets {
			if form.Get("Filter.2.Name") == "availability-zone" && s.zone != form.Get("Filter.2.Value.1") {
				continue
			}
			_, _ = fmt.Fprintf(&items, "<item><subnetId>%s</subnetId><vpcId>vpc-1</vpcId><cidrBlock>%s</cidrBlock><availabilityZone>%s</availabilityZone></item>", s.id, s.cidr, s.zone)
		}
		_, _ = fmt.Fprintf(w, `<R><subnetSet>%s</subnetSet></R>`, items.String())
	case "DescribeSecurityGroups":
		var items strings.Builder
		for id, g := range f.groups {
			if g["name"] != form.Get("Filter.1.Value.1") {
				continue
			}
			_, _ = fmt.Fprintf(&items, "<item><groupId>%s</groupId><ipPermissions>", id)
			for _, p := range g["rules"].([]permission) {
				_, _ = fmt.Fprintf(&items, "<item><ipProtocol>%s</ipProtocol><fromPort>%d</fromPort><toPort>%d</toPort><ipRanges><item><cidrIp>%s</cidrIp></item></ipRanges></item>", p.Protocol, p.Port, p.Port, p.CIDR)
			}
			items.WriteString("</ipPermissions></item>")
		}
		_, _ = fmt.Fprintf(w, `<R><securityGroupInfo>%s</securityGroupInfo></R>`, items.String())
	case "CreateSecurityGroup":
		f.seq++
		id := fmt.Sprintf("sg-%d", f.seq)
		f.groups[id] = map[string]any{"name": form.Get("GroupName"), "rules": []permission{}, "vpc": form.Get("VpcId")}
		_, _ = fmt.Fprintf(w, `<R><groupId>%s</groupId></R>`, id)
	case "AuthorizeSecurityGroupIngress", "RevokeSecurityGroupIngress":
		g := f.groups[form.Get("GroupId")]
		rules := g["rules"].([]permission)
		// EC2 refuses the whole request when one of its rules is there already (or, for a revoke, is not).
		for i := 1; form.Get(fmt.Sprintf("IpPermissions.%d.IpProtocol", i)) != ""; i++ {
			var port int
			_, _ = fmt.Sscan(form.Get(fmt.Sprintf("IpPermissions.%d.FromPort", i)), &port)
			rule := permission{form.Get(fmt.Sprintf("IpPermissions.%d.IpProtocol", i)), port, form.Get(fmt.Sprintf("IpPermissions.%d.IpRanges.1.CidrIp", i))}
			present := false
			for _, r := range rules {
				present = present || r == rule
			}
			if action == "AuthorizeSecurityGroupIngress" && present {
				f.xmlError(w, 400, "InvalidPermission.Duplicate", "the rule exists")
				return
			}
			if action == "RevokeSecurityGroupIngress" && !present {
				f.xmlError(w, 400, "InvalidPermission.NotFound", "no such rule")
				return
			}
			if action == "AuthorizeSecurityGroupIngress" {
				f.descriptions = append(f.descriptions, form.Get(fmt.Sprintf("IpPermissions.%d.IpRanges.1.Description", i)))
			}
		}
		for i := 1; form.Get(fmt.Sprintf("IpPermissions.%d.IpProtocol", i)) != ""; i++ {
			var port int
			_, _ = fmt.Sscan(form.Get(fmt.Sprintf("IpPermissions.%d.FromPort", i)), &port)
			rule := permission{form.Get(fmt.Sprintf("IpPermissions.%d.IpProtocol", i)), port, form.Get(fmt.Sprintf("IpPermissions.%d.IpRanges.1.CidrIp", i))}
			if action == "AuthorizeSecurityGroupIngress" {
				rules = append(rules, rule)
			} else {
				var kept []permission
				for _, r := range rules {
					if r != rule {
						kept = append(kept, r)
					}
				}
				rules = kept
			}
		}
		g["rules"] = rules
		_, _ = fmt.Fprint(w, `<R><return>true</return></R>`)
	case "RunInstances":
		if form.Get("DryRun") == "true" {
			f.xmlError(w, 412, f.dryRunResult, "Request would have succeeded")
			return
		}
		f.launches = append(f.launches, form)
		for _, i := range f.instances {
			if i.tags["Name"] == tagValue(form, "Name") && i.state != "terminated" {
				_, _ = fmt.Fprint(w, instancesXML("R", "instancesSet", i))
				return
			}
		}
		f.seq++
		inst := &fakeInstance{id: fmt.Sprintf("i-%04d", f.seq), name: tagValue(form, "Name"), state: "pending", itype: form.Get("InstanceType"), az: "eu-north-1a", tags: allTags(form)}
		f.instances = append(f.instances, inst)
		_, _ = fmt.Fprint(w, instancesXML("RunInstancesResponse", "instancesSet", inst))
	case "DescribeInstances":
		var matched []*fakeInstance
		for _, i := range f.instances {
			if id := form.Get("InstanceId.1"); id != "" && id != i.id {
				continue
			}
			if !matchesFilters(form, i) {
				continue
			}
			matched = append(matched, i)
		}
		if len(matched) == 0 && form.Get("InstanceId.1") != "" {
			f.xmlError(w, 400, "InvalidInstanceID.NotFound", "The instance ID does not exist")
			return
		}
		start := 0
		if tok := form.Get("NextToken"); tok != "" {
			_, _ = fmt.Sscan(tok, &start)
		}
		next := ""
		if f.pageSize > 0 && start+f.pageSize < len(matched) {
			next = fmt.Sprint(start + f.pageSize)
			matched = matched[start : start+f.pageSize]
		} else {
			matched = matched[start:]
		}
		var b strings.Builder
		b.WriteString("<DescribeInstancesResponse><reservationSet>")
		for _, i := range matched {
			b.WriteString("<item>" + instanceSetXML(i) + "</item>")
		}
		_, _ = fmt.Fprintf(&b, "</reservationSet><nextToken>%s</nextToken></DescribeInstancesResponse>", next)
		_, _ = fmt.Fprint(w, b.String())
	case "TerminateInstances":
		for _, i := range f.instances {
			if i.id == form.Get("InstanceId.1") {
				i.state = "terminated"
				_, _ = fmt.Fprint(w, `<R/>`)
				return
			}
		}
		f.xmlError(w, 400, "InvalidInstanceID.NotFound", "gone")
	default:
		f.xmlError(w, 400, "InvalidAction", "unknown "+action)
	}
}

func tagValue(form url.Values, key string) string {
	for i := 1; form.Get(fmt.Sprintf("TagSpecification.1.Tag.%d.Key", i)) != ""; i++ {
		if form.Get(fmt.Sprintf("TagSpecification.1.Tag.%d.Key", i)) == key {
			return form.Get(fmt.Sprintf("TagSpecification.1.Tag.%d.Value", i))
		}
	}
	return ""
}

func allTags(form url.Values) map[string]string {
	tags := map[string]string{}
	for i := 1; form.Get(fmt.Sprintf("TagSpecification.1.Tag.%d.Key", i)) != ""; i++ {
		tags[form.Get(fmt.Sprintf("TagSpecification.1.Tag.%d.Key", i))] = form.Get(fmt.Sprintf("TagSpecification.1.Tag.%d.Value", i))
	}
	return tags
}

func matchesFilters(form url.Values, i *fakeInstance) bool {
	for n := 1; form.Get(fmt.Sprintf("Filter.%d.Name", n)) != ""; n++ {
		name := form.Get(fmt.Sprintf("Filter.%d.Name", n))
		var values []string
		for v := 1; form.Get(fmt.Sprintf("Filter.%d.Value.%d", n, v)) != ""; v++ {
			values = append(values, form.Get(fmt.Sprintf("Filter.%d.Value.%d", n, v)))
		}
		var have string
		switch {
		case name == "instance-state-name":
			have = i.state
		case strings.HasPrefix(name, "tag:"):
			have = i.tags[strings.TrimPrefix(name, "tag:")]
		}
		ok := false
		for _, v := range values {
			if v == have {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func instanceSetXML(i *fakeInstance) string {
	var tags strings.Builder
	keys := make([]string, 0, len(i.tags))
	for k := range i.tags {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		_, _ = fmt.Fprintf(&tags, "<item><key>%s</key><value>%s</value></item>", k, i.tags[k])
	}
	ip := ""
	if i.state == "running" {
		ip = "<ipAddress>203.0.113.9</ipAddress><privateIpAddress>10.0.0.9</privateIpAddress>"
	}
	return fmt.Sprintf(`<instancesSet><item><instanceId>%s</instanceId><instanceState><name>%s</name></instanceState>%s<instanceType>%s</instanceType><launchTime>2026-10-19T10:00:00.000Z</launchTime><placement><availabilityZone>%s</availabilityZone></placement><tagSet>%s</tagSet></item></instancesSet>`,
		i.id, i.state, ip, i.itype, i.az, tags.String())
}

func instancesXML(root, _ string, i *fakeInstance) string {
	return "<" + root + ">" + instanceSetXML(i) + "</" + root + ">"
}

func (f *fakeEC2) run(id string) {
	for _, i := range f.instances {
		if i.id == id {
			i.state = "running"
		}
	}
}

func spec(name string) compute.InstanceSpec {
	owner := compute.Owner{Cluster: "c1", Pool: "burst"}
	return compute.InstanceSpec{
		Name: name, Region: "eu-north-1", Size: "t3.medium", UserData: "#cloud-config\nusers: []\n", Labels: owner.Labels(name),
		ControlPlaneCIDRs: []string{"203.0.113.5/32"}, MultiSite: true,
	}
}

func TestCreateLaunchesATaggedIMDSv2MachineFromTheNewestUbuntuImage(t *testing.T) {
	f, p := newFakeEC2(t)

	instance, err := p.Create(context.Background(), spec("burst-a"))
	if err != nil {
		t.Fatal(err)
	}
	if instance.ID != "eu-north-1/i-0002" || instance.Name != "burst-a" || instance.State != compute.StatePending {
		t.Errorf("instance = %+v", instance)
	}
	if len(f.launches) != 1 {
		t.Fatalf("%d launches", len(f.launches))
	}
	launch := f.launches[0]
	if launch.Get("ImageId") != "ami-new-false" || launch.Get("InstanceType") != "t3.medium" {
		t.Errorf("image %q type %q", launch.Get("ImageId"), launch.Get("InstanceType"))
	}
	if launch.Get("MetadataOptions.HttpTokens") != "required" || launch.Get("MetadataOptions.HttpPutResponseHopLimit") != "1" {
		t.Error("the instance metadata service must need IMDSv2 and stop at one hop, so pods cannot read the instance's credentials")
	}
	if launch.Get("CreditSpecification.CpuCredits") != "standard" {
		t.Error("a burstable instance must not run on unlimited credits")
	}
	raw, _ := base64.StdEncoding.DecodeString(launch.Get("UserData"))
	if string(raw) != "#cloud-config\nusers: []\n" {
		t.Errorf("user data = %q", raw)
	}
	for _, resource := range []string{"1", "2"} {
		if tags := tagsOf(launch, "TagSpecification."+resource); tags[compute.LabelManaged] != "true" || tags["Name"] != "burst-a" || tags[compute.LabelNode] != "burst-a" {
			t.Errorf("tags of resource %s = %v", resource, tags)
		}
	}
	if launch.Get("TagSpecification.1.ResourceType") != "instance" || launch.Get("TagSpecification.2.ResourceType") != "volume" {
		t.Error("both the instance and its volume must be tagged when they are created")
	}
	if launch.Get("BlockDeviceMapping.1.Ebs.DeleteOnTermination") != "true" || launch.Get("BlockDeviceMapping.1.Ebs.VolumeSize") != "30" {
		t.Error("the root volume must go with the instance")
	}
	if launch.Get("ClientToken") == "" || launch.Get("SecurityGroupId.1") == "" {
		t.Error("a launch needs an idempotency token and the cluster's security group")
	}
}

func tagsOf(form url.Values, prefix string) map[string]string {
	tags := map[string]string{}
	for i := 1; form.Get(fmt.Sprintf("%s.Tag.%d.Key", prefix, i)) != ""; i++ {
		tags[form.Get(fmt.Sprintf("%s.Tag.%d.Key", prefix, i))] = form.Get(fmt.Sprintf("%s.Tag.%d.Value", prefix, i))
	}
	return tags
}

func TestAnArmSizeGetsAnArmImage(t *testing.T) {
	f, p := newFakeEC2(t)
	f.arch = "arm64"
	s := spec("burst-a")
	s.Size = "t4g.medium"
	if _, err := p.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if got := f.launches[0].Get("ImageId"); got != "ami-new-true" {
		t.Errorf("image = %q, want the arm64 one", got)
	}
}

func TestTheSecurityGroupAllowsInOnlyWhatTheClusterNeeds(t *testing.T) {
	f, p := newFakeEC2(t)
	if _, err := p.Create(context.Background(), spec("burst-a")); err != nil {
		t.Fatal(err)
	}
	if len(f.groups) != 1 {
		t.Fatalf("%d groups", len(f.groups))
	}
	for _, g := range f.groups {
		rules := g["rules"].([]permission)
		got := map[string]bool{}
		for _, r := range rules {
			got[fmt.Sprintf("%s/%d/%s", r.Protocol, r.Port, r.CIDR)] = true
		}
		want := []string{"tcp/22/203.0.113.5/32", "tcp/10250/203.0.113.5/32", "udp/51820/0.0.0.0/0"}
		if len(got) != 3 {
			t.Errorf("rules = %v", got)
		}
		for _, w := range want {
			if !got[w] {
				t.Errorf("missing rule %s in %v", w, got)
			}
		}
	}
}

func TestTheGroupIsReusedAndItsManagedRulesFollowTheControlPlane(t *testing.T) {
	f, p := newFakeEC2(t)
	if _, err := p.Create(context.Background(), spec("burst-a")); err != nil {
		t.Fatal(err)
	}
	for _, g := range f.groups { // a rule of the user's, on a port Geass does not manage
		g["rules"] = append(g["rules"].([]permission), permission{"tcp", 8080, "10.0.0.0/8"})
	}
	moved := spec("burst-b")
	moved.ControlPlaneCIDRs = []string{"203.0.113.77/32"}
	if _, err := p.Create(context.Background(), moved); err != nil {
		t.Fatal(err)
	}
	if len(f.groups) != 1 {
		t.Fatalf("%d groups, want the one to be reused", len(f.groups))
	}
	for _, g := range f.groups {
		text := make([]string, 0, len(g["rules"].([]permission)))
		for _, r := range g["rules"].([]permission) {
			text = append(text, fmt.Sprintf("%s/%d/%s", r.Protocol, r.Port, r.CIDR))
		}
		joined := strings.Join(text, " ")
		if strings.Contains(joined, "203.0.113.5/32") || !strings.Contains(joined, "tcp/22/203.0.113.77/32") {
			t.Errorf("rules = %s", joined)
		}
		if !strings.Contains(joined, "tcp/8080/10.0.0.0/8") {
			t.Errorf("the user's own rule was removed: %s", joined)
		}
	}
}

func TestASecurityGroupTheUserNamesIsUsedAsItIs(t *testing.T) {
	f, p := newFakeEC2(t)
	s := spec("burst-a")
	s.Settings = map[string]string{SettingSecurityGroupID: "sg-mine", SettingSubnetID: "subnet-1"}
	if _, err := p.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if len(f.groups) != 0 {
		t.Error("a group was made although one was named")
	}
	launch := f.launches[0]
	if launch.Get("NetworkInterface.1.SecurityGroupId.1") != "sg-mine" || launch.Get("NetworkInterface.1.SubnetId") != "subnet-1" || launch.Get("NetworkInterface.1.AssociatePublicIpAddress") != "true" {
		t.Errorf("network interface = %v", launch)
	}
}

func TestARepeatedCreateIsTheSameLaunch(t *testing.T) {
	f, p := newFakeEC2(t)
	a, _ := p.Create(context.Background(), spec("burst-a"))
	b, _ := p.Create(context.Background(), spec("burst-a"))
	if a.ID != b.ID || len(f.instances) != 1 {
		t.Errorf("a repeated create made %d machines", len(f.instances))
	}
	if f.launches[0].Get("ClientToken") != f.launches[1].Get("ClientToken") {
		t.Error("the idempotency token must be the same for the same machine")
	}
}

func TestAMismatchedRepeatFindsTheMachineTheFirstTryMade(t *testing.T) {
	f, p := newFakeEC2(t)
	first, _ := p.Create(context.Background(), spec("burst-a"))
	f.fail["RunInstances"] = "IdempotentParameterMismatch"
	again, err := p.Create(context.Background(), spec("burst-a"))
	if err != nil || again.ID != first.ID {
		t.Fatalf("again = %+v, %v", again, err)
	}
}

func TestGetListAndDeleteWorkOnTheRegionInTheID(t *testing.T) {
	f, p := newFakeEC2(t)
	created, _ := p.Create(context.Background(), spec("burst-a"))
	f.run("i-0002")

	got, err := p.Get(context.Background(), created.ID)
	if err != nil || !got.Ready() || got.PublicIPv4 != "203.0.113.9" || got.PrivateIPv4 != "10.0.0.9" || got.Region != "eu-north-1" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if got.Labels[compute.LabelNode] != "burst-a" || got.Name != "burst-a" {
		t.Errorf("labels = %v name = %q", got.Labels, got.Name)
	}
	if err := p.Delete(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(context.Background(), "eu-north-1/i-9999"); err != nil {
		t.Errorf("deleting a machine that is gone: %v", err)
	}
	after, _ := p.Get(context.Background(), created.ID)
	if after.State != compute.StateGone {
		t.Errorf("a terminated machine is %s, want Gone", after.State)
	}
	if _, err := p.Get(context.Background(), "eu-north-1/i-9999"); !errors.Is(err, compute.ErrNotFound) {
		t.Errorf("an unknown machine: %v", err)
	}
}

func TestListFindsOnlyTheOwnersLiveMachinesAcrossPages(t *testing.T) {
	f, p := newFakeEC2(t)
	f.pageSize = 2
	for _, name := range []string{"a", "b", "c"} {
		if _, err := p.Create(context.Background(), spec("burst-"+name)); err != nil {
			t.Fatal(err)
		}
	}
	other := spec("web-a")
	other.Labels = compute.Owner{Cluster: "someone-else", Pool: "burst"}.Labels("web-a")
	if _, err := p.Create(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(context.Background(), "eu-north-1/i-0002"); err != nil {
		t.Fatal(err)
	}

	got, err := p.List(context.Background(), compute.Owner{Cluster: "c1", Pool: "burst"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("listed %d machines, want the two live ones of the owner", len(got))
	}
	for _, i := range got {
		if i.Labels[compute.LabelCluster] != "c1" || i.State == compute.StateGone {
			t.Errorf("listed %+v", i)
		}
	}
}

func TestProviderFailuresBecomeTheErrorsCallersActOn(t *testing.T) {
	for code, check := range map[string]func(error) bool{
		"InstanceLimitExceeded":        compute.IsQuota,
		"VcpuLimitExceeded":            compute.IsQuota,
		"InsufficientInstanceCapacity": func(err error) bool { var c *compute.CapacityError; return errors.As(err, &c) },
		"UnauthorizedOperation":        func(err error) bool { return errors.Is(err, compute.ErrAuth) },
		"AuthFailure":                  func(err error) bool { return errors.Is(err, compute.ErrAuth) },
	} {
		t.Run(code, func(t *testing.T) {
			f, p := newFakeEC2(t)
			f.fail["RunInstances"] = code
			if _, err := p.Create(context.Background(), spec("burst-a")); err == nil || !check(err) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestVerifyNamesTheAccountAndWarnsWhenLaunchingIsNotAllowed(t *testing.T) {
	f, p := newFakeEC2(t)
	account, err := p.Verify(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if account.Name != "AWS account 123456789012" || len(account.Warnings) != 0 {
		t.Errorf("account = %+v", account)
	}
	f.dryRunResult = "UnauthorizedOperation"
	account, err = p.Verify(context.Background())
	if err != nil || len(account.Warnings) != 1 || !strings.Contains(account.Warnings[0], "may not launch") {
		t.Errorf("account = %+v, %v", account, err)
	}
}

func TestSizesAreSmallestFirstAndLeaveOutHugeOnes(t *testing.T) {
	_, p := newFakeEC2(t)
	sizes, err := p.Sizes(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 2 || sizes[0].ID != "t3.medium" || sizes[1].ID != "t3.large" || sizes[0].MemoryMiB != 4096 {
		t.Errorf("sizes = %+v", sizes)
	}
}

func TestStatesAreTranslated(t *testing.T) {
	for in, want := range map[string]compute.State{
		"pending": compute.StatePending, "running": compute.StateRunning, "stopped": compute.StateStopped,
		"shutting-down": compute.StateTerminating, "terminated": compute.StateGone,
	} {
		if got := stateOf(in); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
}

func TestTheProviderRegistersWithTheStorageConnectionsCredentialKeys(t *testing.T) {
	d, ok := compute.Lookup(ID)
	if !ok {
		t.Fatal("not registered")
	}
	keys := map[string]bool{}
	for _, f := range d.Fields {
		keys[f.Key] = true
	}
	if !keys["accessKeyId"] || !keys["secretAccessKey"] {
		t.Errorf("fields = %+v", d.Fields)
	}
	if _, err := compute.New(ID, compute.Credentials{"accessKeyId": "a"}, compute.Options{}); err == nil {
		t.Error("a provider was built without the secret key")
	}
	if missing := d.MissingFields(compute.Credentials{"roleArn": "arn:aws:iam::123456789012:role/geass-x"}); len(missing) != 0 {
		t.Errorf("a role alone is complete, but %v is missing", missing)
	}
}

const testSessionToken = "FwoGZXIvYXdzEXAMPLE+SESSION/token="

// temporaryProvider builds the provider of a connection that holds temporary credentials, the way the operator does.
func temporaryProvider(t *testing.T, base string, creds compute.Credentials) *Provider {
	t.Helper()
	built, err := compute.New(ID, creds, compute.Options{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	return built.(*Provider)
}

func TestTheSessionTokenIsAnOptionalSecretCredential(t *testing.T) {
	d, ok := compute.Lookup(ID)
	if !ok {
		t.Fatal("not registered")
	}
	var found bool
	for _, f := range d.Fields {
		if f.Key == keySessionToken {
			found = true
			if !f.Secret || !f.Optional {
				t.Errorf("the session token must be a secret that may be left out: %+v", f)
			}
		}
	}
	if !found {
		t.Fatalf("no session token among the fields: %+v", d.Fields)
	}
	if missing := d.MissingFields(compute.Credentials{"accessKeyId": "a", "secretAccessKey": "s"}); len(missing) != 0 {
		t.Errorf("a connection made before the session token existed is still complete, but %v is missing", missing)
	}
	if p := temporaryProvider(t, "", compute.Credentials{"accessKeyId": "a", "secretAccessKey": "s", "sessionToken": " " + testSessionToken + "\n"}); p.sessionToken != testSessionToken {
		t.Errorf("session token = %q", p.sessionToken)
	}
}

func TestAKeyWithoutASessionTokenSendsNoneAndSignsTheSameHeadersAsEver(t *testing.T) {
	f, p := newFakeEC2(t)
	ctx := context.Background()
	if _, err := p.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	created, err := p.Create(ctx, spec("burst-a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(ctx, created.ID); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for _, call := range f.seen {
		seen[call.action] = true
		if call.token != "" || call.signedHeaders != "host;x-amz-content-sha256;x-amz-date" {
			t.Errorf("%s: token %q, signed headers %q", call.action, call.token, call.signedHeaders)
		}
	}
	for _, action := range []string{"GetCallerIdentity", "RunInstances", "TerminateInstances"} {
		if !seen[action] {
			t.Errorf("%s was never called, so it was never checked", action)
		}
	}
}

func TestTemporaryCredentialsSendTheSessionTokenOnEveryRequestAndSignIt(t *testing.T) {
	f, base := newFakeEC2Server(t)
	f.wantToken = testSessionToken
	p := temporaryProvider(t, base, compute.Credentials{"accessKeyId": "AKIDEXAMPLE", "secretAccessKey": "secret", "sessionToken": testSessionToken, "region": "eu-north-1"})
	ctx := context.Background()

	account, err := p.Verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if account.Name != "AWS account 123456789012" || len(account.Warnings) != 0 {
		t.Errorf("account = %+v", account)
	}
	created, err := p.Create(ctx, spec("burst-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Get(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(ctx, created.ID); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for _, call := range f.seen {
		seen[call.action] = true
		if call.token != testSessionToken || call.signedHeaders != "host;x-amz-content-sha256;x-amz-date;x-amz-security-token" {
			t.Errorf("%s: token %q, signed headers %q", call.action, call.token, call.signedHeaders)
		}
	}
	for _, action := range []string{"GetCallerIdentity", "DescribeInstances", "RunInstances", "TerminateInstances"} {
		if !seen[action] {
			t.Errorf("%s was never called, so it was never checked", action)
		}
	}

	// The fake refuses temporary credentials sent without their token, as AWS does.
	plain := New("AKIDEXAMPLE", "secret", "eu-north-1", compute.Options{BaseURL: base})
	if _, err := plain.Verify(ctx); !errors.Is(err, compute.ErrAuth) {
		t.Errorf("a key without the token should be refused, got %v", err)
	}
}

// An hour after they were made, temporary credentials are refused with ExpiredToken. That is not a refusal for good: the
// operator that issues them replaces them in the connection, so it must not read as an auth error, which fails a node.
func TestAnExpiredSessionTokenIsNotTreatedAsRefusedCredentials(t *testing.T) {
	f, base := newFakeEC2Server(t)
	p := temporaryProvider(t, base, compute.Credentials{"accessKeyId": "AKIDEXAMPLE", "secretAccessKey": "secret", "sessionToken": testSessionToken})
	ctx := context.Background()

	f.fail["TerminateInstances"] = "ExpiredToken"
	err := p.Delete(ctx, "eu-north-1/i-0001")
	if err == nil || errors.Is(err, compute.ErrAuth) || !strings.Contains(err.Error(), "ExpiredToken") {
		t.Errorf("Delete: %v", err)
	}
	f.fail["GetCallerIdentity"] = "ExpiredToken"
	if _, err := p.Verify(ctx); err == nil || errors.Is(err, compute.ErrAuth) || !strings.Contains(err.Error(), "ExpiredToken") {
		t.Errorf("Verify: %v", err)
	}
}

func TestTheExpiryTheConnectionHoldsIsReportedBecauseAWSDoesNotSayWhen(t *testing.T) {
	expires := time.Date(2026, time.October, 22, 14, 30, 0, 0, time.UTC)
	base := compute.Credentials{"accessKeyId": "AKIDEXAMPLE", "secretAccessKey": "secret"}
	with := func(extra map[string]string) compute.Credentials {
		creds := compute.Credentials{}
		maps.Copy(creds, base)
		maps.Copy(creds, extra)
		return creds
	}
	for name, tc := range map[string]struct {
		creds     compute.Credentials
		expiresAt time.Time
		temporary bool
		warning   string
	}{
		"temporary credentials with their expiry": {with(map[string]string{"sessionToken": testSessionToken, "expiresAt": "2026-10-22T14:30:00Z"}), expires, true, ""},
		"an expiry given in another zone":         {with(map[string]string{"sessionToken": testSessionToken, "expiresAt": "2026-10-22T16:30:00+02:00"}), expires, true, ""},
		"a key with an expiry of its own":         {with(map[string]string{"expiresAt": "2026-10-22T14:30:00Z"}), expires, false, ""},
		"temporary credentials with none given":   {with(map[string]string{"sessionToken": testSessionToken}), time.Time{}, true, ""},
		"an ordinary key":                         {base, time.Time{}, false, ""},
		"an expiry that is not a time":            {with(map[string]string{"sessionToken": testSessionToken, "expiresAt": "tomorrow"}), time.Time{}, true, "RFC 3339"},
	} {
		t.Run(name, func(t *testing.T) {
			f, base := newFakeEC2Server(t)
			p := temporaryProvider(t, base, tc.creds)
			account, err := p.Verify(context.Background())
			if err != nil {
				t.Fatalf("a connection whose expiry cannot be read still works: %v", err)
			}
			if !account.ExpiresAt.Equal(tc.expiresAt) || account.Temporary != tc.temporary {
				t.Errorf("expires %v, temporary %v; want %v, %v", account.ExpiresAt, account.Temporary, tc.expiresAt, tc.temporary)
			}
			switch {
			case tc.warning == "" && len(account.Warnings) != 0:
				t.Errorf("warnings = %v", account.Warnings)
			case tc.warning != "" && (len(account.Warnings) != 1 || !strings.Contains(account.Warnings[0], tc.warning)):
				t.Errorf("warnings = %v, want one about %q", account.Warnings, tc.warning)
			}
			if tc.temporary {
				// AWS is never asked when the credentials end: GetCallerIdentity does not say.
				for _, call := range f.seen {
					if call.action != "GetCallerIdentity" && call.action != "DescribeInstances" && call.action != "RunInstances" {
						t.Errorf("Verify called %s", call.action)
					}
				}
			}
		})
	}
}

func controlPlaneGroup(f *fakeEC2) {
	f.groups["sg-cp"] = map[string]any{"name": "control-plane", "rules": []permission{{"tcp", 22, "198.51.100.1/32"}}}
}

func TestAMachinesAddressIsOpenedOnTheControlPlanesGroupAndClosedAgain(t *testing.T) {
	f, p := newFakeEC2(t)
	controlPlaneGroup(f)
	target := compute.AccessTarget{ID: "sg-cp", Region: "eu-north-1"}
	rules := []compute.AccessRule{{Protocol: "tcp", Port: 6443, CIDR: "203.0.113.9/32"}, {Protocol: "udp", Port: 51820, CIDR: "203.0.113.9/32"}}

	if err := p.AllowAccess(context.Background(), target, rules); err != nil {
		t.Fatal(err)
	}
	got := f.groups["sg-cp"]["rules"].([]permission)
	if len(got) != 3 {
		t.Fatalf("rules = %v", got)
	}
	for _, d := range f.descriptions {
		if d != "geass" {
			t.Errorf("a rule Geass added is not marked as Geass's: %q", d)
		}
	}
	// The rule that was there stays untouched.
	if got[0] != (permission{"tcp", 22, "198.51.100.1/32"}) {
		t.Errorf("the control plane's own rule was changed: %v", got)
	}

	if err := p.RevokeAccess(context.Background(), target, rules); err != nil {
		t.Fatal(err)
	}
	got = f.groups["sg-cp"]["rules"].([]permission)
	if len(got) != 1 || got[0].Port != 22 {
		t.Errorf("after revoking: %v", got)
	}
}

func TestOpeningAddressesThatAreAlreadyOpenIsNotAnErrorAndStillOpensTheRest(t *testing.T) {
	f, p := newFakeEC2(t)
	controlPlaneGroup(f)
	target := compute.AccessTarget{ID: "sg-cp", Region: "eu-north-1"}
	if err := p.AllowAccess(context.Background(), target, []compute.AccessRule{{Protocol: "tcp", Port: 6443, CIDR: "203.0.113.9/32"}}); err != nil {
		t.Fatal(err)
	}
	// One of these two is there already: EC2 refuses the pair, so each is tried alone.
	err := p.AllowAccess(context.Background(), target, []compute.AccessRule{
		{Protocol: "tcp", Port: 6443, CIDR: "203.0.113.9/32"}, {Protocol: "udp", Port: 51820, CIDR: "203.0.113.9/32"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.groups["sg-cp"]["rules"].([]permission); len(got) != 3 {
		t.Errorf("rules = %v, want the new one added", got)
	}
	if err := p.RevokeAccess(context.Background(), target, []compute.AccessRule{{Protocol: "tcp", Port: 6443, CIDR: "203.0.113.200/32"}}); err != nil {
		t.Errorf("revoking a rule that is not there: %v", err)
	}
}

// EC2 appends about fifteen hundred characters of encoded text to a refusal. The sentence before it says what was
// refused and by which policy, which is all a person can use, so it is the message.
func TestARefusalKeepsItsReasonAndLosesTheEncodedBlob(t *testing.T) {
	reason := "You are not authorized to perform this operation. User: arn:aws:iam::123456789012:user/geass is not authorized to perform: ec2:RunInstances on resource: arn:aws:ec2:eu-north-1:123456789012:instance/* with an explicit deny in a service control policy: arn:aws:organizations::111111111111:policy/o-abc/service_control_policy/p-xyz."
	blob := " Encoded authorization failure message: " + strings.Repeat("93B4d2qEiqhOnd62So", 80)

	for name, body := range map[string]string{
		"EC2": `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>` + reason + blob + `</Message></Error></Errors></Response>`,
		"STS": `<ErrorResponse><Error><Code>UnauthorizedOperation</Code><Message>` + reason + blob + `</Message></Error></ErrorResponse>`,
	} {
		code, message := parseError([]byte(body))
		if code != "UnauthorizedOperation" {
			t.Fatalf("%s: code %q", name, code)
		}
		if message != reason {
			t.Fatalf("%s: message %q, want only the reason", name, message)
		}
	}

	_, plain := parseError([]byte(`<Response><Errors><Error><Code>InvalidParameterValue</Code><Message>Value (x) for parameter instanceType is invalid.</Message></Error></Errors></Response>`))
	if plain != "Value (x) for parameter instanceType is invalid." {
		t.Fatalf("a message without the blob is left alone: %q", plain)
	}
	err := classify("POST", "/", 403, []byte(`<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>`+reason+blob+`</Message></Error></Errors></Response>`))
	if !errors.Is(err, compute.ErrAuth) || strings.Contains(err.Error(), "Encoded") || !strings.Contains(err.Error(), "service control policy") {
		t.Fatalf("a refusal is an auth error that names the policy and not the blob: %v", err)
	}
}

// One Provider serves several controllers and the dashboard at once, and it builds a client the first time a service
// and region are used. Run with -race, this fails if the cache is not guarded.
func TestTheClientCacheIsSafeForConcurrentUse(t *testing.T) {
	p := New("key", "secret", "eu-north-1", compute.Options{})
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			p.api("ec2", fmt.Sprintf("region-%d", i%4))
			p.api("sts", "eu-north-1")
		})
	}
	wg.Wait()
	if got := p.api("ec2", "region-0"); got == nil || p.api("ec2", "region-0") != got {
		t.Fatal("a client is made once and then reused")
	}
}

// EC2 answers a repeated token with the instance it launched, even after that instance is terminated, so a node that
// reuses the name of a removed one must send another token.
func TestTheLaunchTokenFollowsTheNodeAndNotOnlyItsName(t *testing.T) {
	spec := compute.InstanceSpec{Name: "web-1", Labels: map[string]string{compute.LabelCluster: "c1"}, Incarnation: "uid-1"}
	same := spec
	if clientToken(spec) != clientToken(same) {
		t.Fatal("a repeated create of one node is the same launch")
	}
	again := spec
	again.Incarnation = "uid-2"
	if clientToken(spec) == clientToken(again) {
		t.Fatal("a new node with the same name must not get the old node's launch back")
	}
}

const testRole = "arn:aws:iam::123456789012:role/geass-GeassRole-ABC"

func TestARoleSignsWithTheCredentialsItIsGivenAndRenewsThemBeforeTheyEnd(t *testing.T) {
	f, base := newFakeEC2Server(t)
	var asked []string
	expires := time.Now().Add(time.Hour)
	assume := func(_ context.Context, role string) (compute.TemporaryCredentials, error) {
		asked = append(asked, role)
		return compute.TemporaryCredentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret", SessionToken: testSessionToken, Expires: expires}, nil
	}
	built, err := compute.New(ID, compute.Credentials{"roleArn": testRole}, compute.Options{BaseURL: base, AssumeRole: assume})
	if err != nil {
		t.Fatal(err)
	}
	p := built.(*Provider)
	ctx := context.Background()
	account, err := p.Verify(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !account.Temporary || !account.ExpiresAt.IsZero() {
		t.Errorf("a role's credentials are renewed by Geass, so the account has no countdown: %+v", account)
	}
	if _, err := p.Sizes(ctx, "eu-north-1"); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != testRole {
		t.Errorf("credentials that still work are kept: asked %v", asked)
	}
	for _, call := range f.seen {
		if call.token != testSessionToken {
			t.Errorf("%s was not signed with the role's session token", call.action)
		}
	}

	expires = time.Now().Add(5 * time.Minute)
	p.expiresAt = expires
	if _, err := p.Sizes(ctx, "eu-north-1"); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 {
		t.Errorf("credentials within 10 minutes of their end are renewed: asked %d times", len(asked))
	}
}

func TestARoleNeedsHostedGeassAndAnARN(t *testing.T) {
	if _, err := compute.New(ID, compute.Credentials{"roleArn": testRole}, compute.Options{}); err == nil || !strings.Contains(err.Error(), "hosted") {
		t.Errorf("a role without a way to assume it: %v", err)
	}
	assume := func(context.Context, string) (compute.TemporaryCredentials, error) {
		return compute.TemporaryCredentials{}, nil
	}
	if _, err := compute.New(ID, compute.Credentials{"roleArn": "geass-role"}, compute.Options{AssumeRole: assume}); err == nil {
		t.Error("a role that is not an ARN was taken")
	}
	if _, err := compute.New(ID, compute.Credentials{}, compute.Options{AssumeRole: assume}); err == nil || !strings.Contains(err.Error(), "Role ARN") {
		t.Errorf("no role and no key: %v", err)
	}
	refused := func(context.Context, string) (compute.TemporaryCredentials, error) {
		return compute.TemporaryCredentials{}, errors.New("the role does not trust Geass")
	}
	built, err := compute.New(ID, compute.Credentials{"roleArn": testRole}, compute.Options{AssumeRole: refused})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := built.Verify(context.Background()); err == nil || !strings.Contains(err.Error(), "does not trust Geass") {
		t.Errorf("a refused role: %v", err)
	}
}

func TestALocalZoneIsTurnedOnGetsASubnetAndAGP2Disk(t *testing.T) {
	f, p := newFakeEC2(t)
	machine := spec("lagos-a")
	machine.Settings = map[string]string{SettingZone: "eu-north-1-los-1a"}

	if _, err := p.Create(context.Background(), machine); err != nil {
		t.Fatal(err)
	}
	if f.zones["eu-north-1-los-1a"].OptIn != "opted-in" {
		t.Error("the Local Zone's group was not turned on")
	}
	made := f.subnets[len(f.subnets)-1]
	if made.zone != "eu-north-1-los-1a" || made.cidr != "172.31.48.0/20" {
		t.Errorf("subnet = %+v, want the first free /20 in the zone", made)
	}
	launch := f.launches[0]
	if launch.Get("NetworkInterface.1.SubnetId") != made.id || launch.Get("NetworkInterface.1.AssociatePublicIpAddress") != "true" {
		t.Errorf("the launch is not in the zone's subnet with a public address: %v", launch)
	}
	if launch.Get("BlockDeviceMapping.1.Ebs.VolumeType") != "gp2" {
		t.Error("a Local Zone sells only gp2 disks")
	}

	if _, err := p.Create(context.Background(), spec("lagos-b")); err != nil {
		t.Fatal(err)
	}
	second := spec("lagos-c")
	second.Settings = map[string]string{SettingZone: "eu-north-1-los-1a"}
	if _, err := p.Create(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	subnets := 0
	for _, s := range f.subnets {
		if s.zone == "eu-north-1-los-1a" {
			subnets++
		}
	}
	if subnets != 1 || f.launches[2].Get("NetworkInterface.1.SubnetId") != made.id {
		t.Errorf("the second launch makes another subnet: %d in the zone", subnets)
	}
	if f.launches[1].Get("BlockDeviceMapping.1.Ebs.VolumeType") != "gp3" {
		t.Error("a launch without a zone keeps gp3")
	}
}

func TestAnAvailabilityZoneUsesItsDefaultSubnetAndGP3(t *testing.T) {
	f, p := newFakeEC2(t)
	machine := spec("az-a")
	machine.Settings = map[string]string{SettingZone: "eu-north-1a"}
	if _, err := p.Create(context.Background(), machine); err != nil {
		t.Fatal(err)
	}
	if launch := f.launches[0]; launch.Get("NetworkInterface.1.SubnetId") != "subnet-a" || launch.Get("BlockDeviceMapping.1.Ebs.VolumeType") != "gp3" {
		t.Errorf("launch = %v", launch)
	}
	machine = spec("nowhere")
	machine.Settings = map[string]string{SettingZone: "eu-north-9z"}
	if _, err := p.Create(context.Background(), machine); err == nil || !strings.Contains(err.Error(), "zone eu-north-9z") {
		t.Errorf("an unknown zone: %v", err)
	}
}

func TestFreeBlockSkipsTheBlocksInUse(t *testing.T) {
	for _, tc := range []struct {
		used []string
		want string
	}{
		{nil, "10.0.0.0/20"},
		{[]string{"10.0.0.0/20", "10.0.32.0/24"}, "10.0.16.0/20"},
		{[]string{"10.0.0.0/18"}, "10.0.64.0/20"},
	} {
		if got, err := freeBlock("10.0.0.0/16", tc.used, 20); err != nil || got != tc.want {
			t.Errorf("freeBlock(%v) = %q, %v; want %q", tc.used, got, err, tc.want)
		}
	}
	if _, err := freeBlock("10.0.0.0/20", []string{"10.0.0.0/20"}, 20); err == nil {
		t.Error("a full range has no free block")
	}
}

// zoneAction answers the calls for zones, VPCs, and new subnets, and is false for any other action.
func (f *fakeEC2) zoneAction(w http.ResponseWriter, action string, form url.Values) bool {
	switch action {
	case "DescribeAvailabilityZones":
		z, ok := f.zones[form.Get("ZoneName.1")]
		if !ok {
			f.xmlError(w, 400, "InvalidParameterValue", "no such zone")
			return true
		}
		_, _ = fmt.Fprintf(w, `<R><availabilityZoneInfo><item><zoneName>%s</zoneName><zoneType>%s</zoneType><groupName>%s</groupName><optInStatus>%s</optInStatus></item></availabilityZoneInfo></R>`, z.Name, z.Type, z.Group, z.OptIn)
	case "ModifyAvailabilityZoneGroup":
		for _, z := range f.zones {
			if z.Group == form.Get("GroupName") {
				z.OptIn = form.Get("OptInStatus")
			}
		}
		_, _ = fmt.Fprint(w, `<R><return>true</return></R>`)
	case "DescribeVpcs":
		_, _ = fmt.Fprint(w, `<R><vpcSet><item><vpcId>vpc-1</vpcId><cidrBlock>172.31.0.0/16</cidrBlock></item></vpcSet></R>`)
	case "CreateSubnet":
		if tags := tagsOf(form, "TagSpecification.1"); tags[compute.LabelManaged] != "true" || form.Get("TagSpecification.1.ResourceType") != "subnet" {
			f.xmlError(w, 403, "UnauthorizedOperation", "the role makes only subnets tagged geass-managed=true")
			return true
		}
		f.seq++
		id := fmt.Sprintf("subnet-%d", f.seq)
		f.subnets = append(f.subnets, fakeSubnet{id, form.Get("AvailabilityZone"), form.Get("CidrBlock")})
		_, _ = fmt.Fprintf(w, `<R><subnet><subnetId>%s</subnetId></subnet></R>`, id)
	default:
		return false
	}
	return true
}
