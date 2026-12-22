/*
Copyright 2026 Adegoke Adewoye. All rights reserved.
*/

package aws

import (
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/degoke/geass/pkg/compute"
)

// zone is what the driver needs to know about an Availability Zone or a Local Zone.
type zone struct {
	Name   string `xml:"zoneName"`
	Type   string `xml:"zoneType"`
	Group  string `xml:"groupName"`
	OptIn  string `xml:"optInStatus"`
	Parent string `xml:"parentZoneName"`
}

// local is true for a Local Zone or a Wavelength Zone, which sell fewer disk types than their region.
func (z zone) local() bool { return z.Type != "" && z.Type != "availability-zone" }

// volumeType is the root disk type that the zone sells: Local Zones such as Lagos sell only gp2.
func (z zone) volumeType() string {
	if z.local() {
		return "gp2"
	}
	return "gp3"
}

// zoneOptInWait is how long the driver waits for a zone group that it turned on.
var zoneOptInWait = 60 * time.Second

// placement is the subnet and the root disk type of a launch: the subnet setting, or a subnet in the zone setting.
func (p *Provider) placement(ctx context.Context, region string, spec compute.InstanceSpec) (subnet, volume string, err error) {
	subnet = strings.TrimSpace(spec.Settings[SettingSubnetID])
	name := strings.TrimSpace(spec.Settings[SettingZone])
	if name == "" {
		return subnet, "gp3", nil
	}
	var z zone
	if subnet == "" {
		z, subnet, err = p.placeInZone(ctx, region, name)
	} else {
		z, err = p.describeZone(ctx, region, name)
	}
	if err != nil {
		return "", "", fmt.Errorf("zone %s: %w", name, err)
	}
	return subnet, z.volumeType(), nil
}

func (p *Provider) describeZone(ctx context.Context, region, name string) (zone, error) {
	body, err := p.ec2(ctx, region, url.Values{
		paramAction: {"DescribeAvailabilityZones"}, "AllAvailabilityZones": {valueTrue}, "ZoneName.1": {name},
	})
	if err != nil {
		return zone{}, err
	}
	var parsed struct {
		Zones []zone `xml:"availabilityZoneInfo>item"`
	}
	if err := xml.Unmarshal(body, &parsed); err != nil || len(parsed.Zones) == 0 {
		return zone{}, fmt.Errorf("%s has no zone %s", region, name)
	}
	return parsed.Zones[0], nil
}

// placeInZone gets the zone ready for a launch: it turns on the zone's group if it is off, and finds or makes a
// subnet there in the default VPC. A Local Zone is off until the account turns it on, and the default VPC has no
// subnet in it.
func (p *Provider) placeInZone(ctx context.Context, region, name string) (zone, string, error) {
	z, err := p.describeZone(ctx, region, name)
	if err != nil {
		return z, "", err
	}
	if z.OptIn == "not-opted-in" {
		if _, err := p.ec2(ctx, region, url.Values{
			paramAction: {"ModifyAvailabilityZoneGroup"}, "GroupName": {z.Group}, "OptInStatus": {"opted-in"},
		}); err != nil {
			return z, "", fmt.Errorf("turn on the zone group %s: %w", z.Group, err)
		}
		deadline := time.Now().Add(zoneOptInWait)
		for z.OptIn != "opted-in" {
			if time.Now().After(deadline) {
				return z, "", fmt.Errorf("the zone group %s is not on yet: try again in a few minutes", z.Group)
			}
			select {
			case <-ctx.Done():
				return z, "", ctx.Err()
			case <-time.After(2 * time.Second):
			}
			if z, err = p.describeZone(ctx, region, name); err != nil {
				return z, "", err
			}
		}
	}
	vpc, cidr, err := p.defaultVPC(ctx, region)
	if err != nil {
		return z, "", err
	}
	if subnet, err := p.subnetIn(ctx, region, vpc, name); err != nil || subnet != "" {
		return z, subnet, err
	}
	subnet, err := p.createSubnet(ctx, region, vpc, cidr, name)
	var ec2Err *ec2Error
	if errors.As(err, &ec2Err) && ec2Err.Code == "InvalidSubnet.Conflict" {
		// Another launch made the subnet at the same moment.
		subnet, err = p.subnetIn(ctx, region, vpc, name)
	}
	return z, subnet, err
}

func (p *Provider) defaultVPC(ctx context.Context, region string) (id, cidr string, err error) {
	body, err := p.ec2(ctx, region, url.Values{
		paramAction: {"DescribeVpcs"}, "Filter.1.Name": {"is-default"}, "Filter.1.Value.1": {valueTrue},
	})
	if err != nil {
		return "", "", err
	}
	var parsed struct {
		ID   string `xml:"vpcSet>item>vpcId"`
		CIDR string `xml:"vpcSet>item>cidrBlock"`
	}
	_ = xml.Unmarshal(body, &parsed)
	if parsed.ID == "" {
		return "", "", fmt.Errorf("%s has no default VPC: give a subnet ID in the zone instead", region)
	}
	return parsed.ID, parsed.CIDR, nil
}

func (p *Provider) subnetIn(ctx context.Context, region, vpc, zoneName string) (string, error) {
	body, err := p.ec2(ctx, region, url.Values{
		paramAction:     {"DescribeSubnets"},
		"Filter.1.Name": {"vpc-id"}, "Filter.1.Value.1": {vpc},
		"Filter.2.Name": {"availability-zone"}, "Filter.2.Value.1": {zoneName},
	})
	if err != nil {
		return "", err
	}
	var parsed struct {
		Subnets []struct {
			ID string `xml:"subnetId"`
		} `xml:"subnetSet>item"`
	}
	_ = xml.Unmarshal(body, &parsed)
	if len(parsed.Subnets) == 0 {
		return "", nil
	}
	return parsed.Subnets[0].ID, nil
}

// createSubnet makes a /20 in the zone, in the first part of the VPC's range that no subnet uses.
func (p *Provider) createSubnet(ctx context.Context, region, vpc, vpcCIDR, zoneName string) (string, error) {
	body, err := p.ec2(ctx, region, url.Values{paramAction: {"DescribeSubnets"}, "Filter.1.Name": {"vpc-id"}, "Filter.1.Value.1": {vpc}})
	if err != nil {
		return "", err
	}
	var parsed struct {
		CIDRs []string `xml:"subnetSet>item>cidrBlock"`
	}
	_ = xml.Unmarshal(body, &parsed)
	block, err := freeBlock(vpcCIDR, parsed.CIDRs, 20)
	if err != nil {
		return "", err
	}
	values := url.Values{paramAction: {"CreateSubnet"}, "VpcId": {vpc}, "CidrBlock": {block}, "AvailabilityZone": {zoneName}}
	values.Set("TagSpecification.1.ResourceType", "subnet")
	tagParams(values, "TagSpecification.1", map[string]string{compute.LabelManaged: valueTrue, tagName: "geass-" + zoneName})
	body, err = p.ec2(ctx, region, values)
	if err != nil {
		return "", err
	}
	var created struct {
		ID string `xml:"subnet>subnetId"`
	}
	_ = xml.Unmarshal(body, &created)
	if created.ID == "" {
		return "", fmt.Errorf("unreadable CreateSubnet answer")
	}
	return created.ID, nil
}

// freeBlock is the first block of the given size in the range that overlaps none of the used blocks.
func freeBlock(within string, used []string, bits int) (string, error) {
	_, outer, err := net.ParseCIDR(within)
	if err != nil || outer.IP.To4() == nil {
		return "", fmt.Errorf("the default VPC's range %q is not an IPv4 block", within)
	}
	outerBits, _ := outer.Mask.Size()
	if outerBits > bits {
		return "", fmt.Errorf("the default VPC's range %s is smaller than a /%d", within, bits)
	}
	var taken []*net.IPNet
	for _, c := range used {
		if _, n, err := net.ParseCIDR(c); err == nil {
			taken = append(taken, n)
		}
	}
	start := binary.BigEndian.Uint32(outer.IP.To4())
	step := uint32(1) << (32 - bits)
	for i := uint32(0); i < uint32(1)<<(bits-outerBits); i++ {
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, start+i*step)
		candidate := &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, 32)}
		free := true
		for _, n := range taken {
			if n.Contains(candidate.IP) || candidate.Contains(n.IP) {
				free = false
				break
			}
		}
		if free {
			return candidate.String(), nil
		}
	}
	return "", fmt.Errorf("the default VPC's range %s has no free /%d", within, bits)
}
