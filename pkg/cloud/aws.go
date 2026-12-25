package cloud

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	defaultAWSRegion          = "us-east-1"
	iamAPIVersion             = "2010-05-08"
	iamActionCreateUser       = "CreateUser"
	iamActionPutUserPolicy    = "PutUserPolicy"
	iamActionCreateAccessKey  = "CreateAccessKey"
	iamActionListAccessKeys   = "ListAccessKeys"
	iamActionDeleteAccessKey  = "DeleteAccessKey"
	iamActionDeleteUserPolicy = "DeleteUserPolicy"
	iamActionDeleteUser       = "DeleteUser"
)

// AWSClient performs a small set of signed S3 and IAM operations without an SDK. With Endpoint set it talks
// to any S3-compatible server instead of AWS.
type AWSClient struct {
	HTTP        *http.Client
	AccessKey   string
	SecretKey   string
	Region      string
	Endpoint    string
	IAMEndpoint string
	// SessionToken is the third part of temporary credentials, such as the ones sts:AssumeRole returns. When it is set
	// every request carries it as X-Amz-Security-Token and the signature covers it. Empty for an IAM user's key.
	SessionToken string
	// BucketActions and ObjectActions are the S3 actions a bucket user's policy allows on the bucket and on
	// the objects in it. Empty means the AWS set; a server that does not know every AWS action name sets its own.
	BucketActions, ObjectActions []string
	// RenewMissingKey makes EnsureBucketUser check that a stored access key still exists and issue a new one
	// when it does not. A server that was reset has forgotten its users, and unlike AWS it can be.
	RenewMissingKey bool
}

// The S3 actions a bucket user may use on AWS: everything an app needs on its own bucket, and nothing that
// changes the bucket itself or reaches another.
var (
	awsBucketActions = []string{"s3:ListBucket", "s3:GetBucketLocation", "s3:ListBucketMultipartUploads", "s3:ListBucketVersions"}
	awsObjectActions = []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:DeleteObjectVersion", "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"}
)

func (c *AWSClient) bucketActions() []string {
	if len(c.BucketActions) > 0 {
		return c.BucketActions
	}
	return awsBucketActions
}

func (c *AWSClient) objectActions() []string {
	if len(c.ObjectActions) > 0 {
		return c.ObjectActions
	}
	return awsObjectActions
}

func (c *AWSClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *AWSClient) region() string {
	if strings.TrimSpace(c.Region) != "" {
		return c.Region
	}
	return defaultAWSRegion
}

// EnsureBucket creates the bucket when it does not already exist.
func (c *AWSClient) EnsureBucket(bucket string) error {
	if strings.TrimSpace(c.Endpoint) != "" {
		return c.ensurePathStyleBucket(bucket)
	}
	region := c.region()
	host := fmt.Sprintf("%s.s3.%s.amazonaws.com", bucket, region)
	if region == "us-east-1" {
		host = fmt.Sprintf("%s.s3.amazonaws.com", bucket)
	}
	body := []byte{}
	if region != "us-east-1" {
		body = fmt.Appendf(nil, `<CreateBucketConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><LocationConstraint>%s</LocationConstraint></CreateBucketConfiguration>`, region)
	}
	req, err := http.NewRequest(http.MethodPut, "https://"+host, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/xml")
	}
	if err := c.sign(req, body, "s3"); err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, s3ListResponseLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode < 300 || resp.StatusCode == http.StatusConflict {
		return nil
	}
	return fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
}

// EnsureBucketUser creates an IAM user scoped to the buckets and returns access keys.
// existingAccess and existingSecret are reused when already stored so CreateAccessKey
// is not called again. Cluster root keys are never returned as a fallback.
func (c *AWSClient) EnsureBucketUser(buckets []string, userName, existingAccess, existingSecret string) (string, string, error) {
	if len(buckets) == 0 || strings.TrimSpace(buckets[0]) == "" {
		return "", "", fmt.Errorf("bucket is required")
	}
	userName = iamUserName(userName)
	if err := c.iamCreateUser(userName); err != nil {
		return "", "", err
	}
	if err := c.iamPutUserPolicy(userName, buckets); err != nil {
		return "", "", err
	}
	if strings.TrimSpace(existingAccess) != "" && strings.TrimSpace(existingSecret) != "" {
		if !c.RenewMissingKey {
			return existingAccess, existingSecret, nil
		}
		keys, err := c.iamListAccessKeys(userName)
		if err != nil {
			return "", "", err
		}
		if slices.Contains(keys, existingAccess) {
			return existingAccess, existingSecret, nil
		}
	}
	return c.iamCreateAccessKey(userName)
}

// DeleteBucketUser removes the scoped IAM user, its access keys, and policy.
// Missing users are treated as already deleted.
func (c *AWSClient) DeleteBucketUser(userName string) error {
	userName = iamUserName(userName)
	keys, err := c.iamListAccessKeys(userName)
	if err != nil && !isIAMNoSuchEntity(err) {
		return err
	}
	for _, key := range keys {
		if err := c.iamDeleteAccessKey(userName, key); err != nil && !isIAMNoSuchEntity(err) {
			return err
		}
	}
	if err := c.iamDeleteUserPolicy(userName); err != nil && !isIAMNoSuchEntity(err) {
		return err
	}
	if err := c.iamDeleteUser(userName); err != nil && !isIAMNoSuchEntity(err) {
		return err
	}
	return nil
}

// DeleteBucket removes the bucket after deleting its objects. Missing buckets
// are treated as already deleted.
func (c *AWSClient) DeleteBucket(bucket string) error {
	if err := c.emptyBucket(bucket); err != nil && !isS3NoSuchBucket(err) {
		return err
	}
	if err := c.deleteBucketRequest(bucket); err != nil && !isS3NoSuchBucket(err) {
		return err
	}
	return nil
}

// DeletePrefix removes every object, object version and incomplete multipart upload whose key
// starts with prefix, leaving the bucket and everything outside the prefix untouched. A trailing
// slash is enforced so "orders-1" cannot also match "orders-10". An empty prefix is rejected
// because it would empty the whole bucket. A missing bucket is treated as already purged.
func (c *AWSClient) DeletePrefix(bucket, prefix string) error {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if strings.TrimSpace(bucket) == "" || prefix == "" {
		return fmt.Errorf("bucket and a non-empty prefix are required to delete a prefix")
	}
	if err := c.emptyPrefix(bucket, prefix+"/"); err != nil && !isS3NoSuchBucket(err) {
		return err
	}
	return nil
}

// DeleteObject removes one object. An object that is already gone counts as removed. An empty key is
// refused because it would address the bucket itself. In a versioned bucket a plain delete only adds
// a delete marker and keeps every older version, so the versions of exactly this key go too.
func (c *AWSClient) DeleteObject(bucket, key string) error {
	if strings.TrimSpace(bucket) == "" || strings.Trim(key, "/") == "" {
		return fmt.Errorf("bucket and key are required to delete an object")
	}
	if err := c.deleteObject(bucket, key, ""); err != nil {
		return err
	}
	if err := c.emptyBucketVersions(bucket, key, key); err != nil && !isS3NoSuchBucket(err) {
		return err
	}
	return nil
}

// ListKeys returns every object key under prefix, across pages. A trailing slash is enforced so
// one folder never lists a sibling that shares its name. An empty prefix is rejected because no
// caller wants the whole bucket. A failure is an error, never an empty list, so a listing that could
// not be read is not mistaken for a folder with nothing in it.
func (c *AWSClient) ListKeys(bucket, prefix string) ([]string, error) {
	objects, err := c.ListObjects(bucket, prefix)
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(objects))
	for i := range objects {
		keys[i] = objects[i].Key
	}
	return keys, nil
}

// S3Object is one object of a listing: its key, when it was last written, and its size in bytes.
type S3Object struct {
	Key          string
	LastModified time.Time
	Size         int64
}

// ListObjects is ListKeys with the time each object was written, which is how the age of an object is known when its
// name does not say.
func (c *AWSClient) ListObjects(bucket, prefix string) ([]S3Object, error) {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if strings.TrimSpace(bucket) == "" || prefix == "" {
		return nil, fmt.Errorf("bucket and a non-empty prefix are required to list keys")
	}
	prefix += "/"
	var all []S3Object
	token := ""
	for page := 0; page < s3EmptyMaxPages; page++ {
		objects, next, err := c.listBucketObjects(bucket, prefix, token)
		if err != nil {
			return nil, err
		}
		all = append(all, objects...)
		if next == "" {
			return all, nil
		}
		if next == token {
			return nil, fmt.Errorf("bucket %s listing did not advance", bucket)
		}
		token = next
	}
	return nil, fmt.Errorf("bucket %s listing exceeded %d pages", bucket, s3EmptyMaxPages)
}

func (c *AWSClient) emptyBucket(bucket string) error {
	return c.emptyPrefix(bucket, "")
}

// emptyPrefix deletes everything under prefix; an empty prefix means the whole bucket.
func (c *AWSClient) emptyPrefix(bucket, prefix string) error {
	token := ""
	for page := 0; page < s3EmptyMaxPages; page++ {
		keys, next, err := c.listBucketKeys(bucket, prefix, token)
		if err != nil {
			return err
		}
		for _, key := range keys {
			if err := c.deleteObject(bucket, key, ""); err != nil && !isS3NoSuchBucket(err) {
				return err
			}
		}
		if next == "" {
			break
		}
		if next == token {
			return fmt.Errorf("bucket %s listing did not advance", bucket)
		}
		token = next
		if page == s3EmptyMaxPages-1 {
			return fmt.Errorf("bucket %s listing exceeded %d pages", bucket, s3EmptyMaxPages)
		}
	}
	if err := c.emptyBucketVersions(bucket, prefix, ""); err != nil && !isS3NoSuchBucket(err) {
		return err
	}
	if err := c.abortMultipartUploads(bucket, prefix); err != nil && !isS3NoSuchBucket(err) {
		return err
	}
	return nil
}

const s3ListResponseLimit = 1 << 20

var s3EmptyMaxPages = 10000

func readHTTPBody(r io.Reader, limit int64) ([]byte, error) {
	payload, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > limit {
		return nil, fmt.Errorf("response exceeded %d bytes", limit)
	}
	return payload, nil
}

func readS3ListBody(r io.Reader) ([]byte, error) {
	return readHTTPBody(r, s3ListResponseLimit)
}

func (c *AWSClient) listBucketKeys(bucket, prefix, continuation string) ([]string, string, error) {
	objects, next, err := c.listBucketObjects(bucket, prefix, continuation)
	if err != nil {
		return nil, "", err
	}
	keys := make([]string, len(objects))
	for i := range objects {
		keys[i] = objects[i].Key
	}
	return keys, next, nil
}

func (c *AWSClient) listBucketObjects(bucket, prefix, continuation string) ([]S3Object, string, error) {
	query := url.Values{"list-type": {"2"}}
	if prefix != "" {
		query.Set("prefix", prefix)
	}
	if continuation != "" {
		query.Set("continuation-token", continuation)
	}
	req, err := http.NewRequest(http.MethodGet, c.bucketURL(bucket)+"?"+query.Encode(), http.NoBody)
	if err != nil {
		return nil, "", err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return nil, "", err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readS3ListBody(resp.Body)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode == http.StatusNotFound || isS3ErrorCode(payload, "NoSuchBucket") {
		return nil, "", fmt.Errorf("AWS S3 NoSuchBucket: %s", strings.TrimSpace(string(payload)))
	}
	if resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
	}
	var parsed struct {
		Contents []struct {
			Key          string `xml:"Key"`
			LastModified string `xml:"LastModified"`
			Size         int64  `xml:"Size"`
		} `xml:"Contents"`
		IsTruncated           bool   `xml:"IsTruncated"`
		NextContinuationToken string `xml:"NextContinuationToken"`
	}
	if err := xml.Unmarshal(payload, &parsed); err != nil {
		return nil, "", fmt.Errorf("S3 ListObjects: %w", err)
	}
	objects := make([]S3Object, 0, len(parsed.Contents))
	for _, item := range parsed.Contents {
		if item.Key == "" {
			continue
		}
		modified, _ := time.Parse(time.RFC3339, item.LastModified)
		objects = append(objects, S3Object{Key: item.Key, LastModified: modified, Size: item.Size})
	}
	if parsed.IsTruncated {
		if parsed.NextContinuationToken == "" {
			return nil, "", fmt.Errorf("bucket %s listing did not advance", bucket)
		}
		return objects, parsed.NextContinuationToken, nil
	}
	return objects, "", nil
}

// emptyBucketVersions deletes every version and delete marker under prefix. When onlyKey is set,
// only the versions of exactly that key go, not those of keys that merely start with it.
func (c *AWSClient) emptyBucketVersions(bucket, prefix, onlyKey string) error {
	return c.runS3MarkerPages(bucket, "version listing did not advance", "version listing exceeded",
		func(keyMarker, versionMarker string) (int, string, string, bool, error) {
			versions, nextKey, nextVersion, truncated, err := c.listBucketVersions(bucket, prefix, keyMarker, versionMarker)
			if err != nil {
				return 0, "", "", false, err
			}
			for _, version := range versions {
				if onlyKey != "" && version.key != onlyKey {
					continue
				}
				if err := c.deleteObject(bucket, version.key, version.versionID); err != nil && !isS3NoSuchBucket(err) {
					return 0, "", "", false, err
				}
			}
			return len(versions), nextKey, nextVersion, truncated, nil
		})
}

type objectVersion struct {
	key       string
	versionID string
}

func (c *AWSClient) listBucketVersions(bucket, prefix, keyMarker, versionMarker string) ([]objectVersion, string, string, bool, error) {
	query := url.Values{"versions": {""}}
	if prefix != "" {
		query.Set("prefix", prefix)
	}
	if keyMarker != "" {
		query.Set("key-marker", keyMarker)
	}
	if versionMarker != "" {
		query.Set("version-id-marker", versionMarker)
	}
	req, err := http.NewRequest(http.MethodGet, c.bucketURL(bucket)+"?"+query.Encode(), http.NoBody)
	if err != nil {
		return nil, "", "", false, err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return nil, "", "", false, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readS3ListBody(resp.Body)
	if err != nil {
		return nil, "", "", false, err
	}
	if resp.StatusCode == http.StatusNotFound || isS3ErrorCode(payload, "NoSuchBucket") {
		return nil, "", "", false, fmt.Errorf("AWS S3 NoSuchBucket: %s", strings.TrimSpace(string(payload)))
	}
	if resp.StatusCode >= 300 {
		return nil, "", "", false, fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
	}
	var parsed struct {
		Versions []struct {
			Key       string `xml:"Key"`
			VersionID string `xml:"VersionId"`
		} `xml:"Version"`
		DeleteMarkers []struct {
			Key       string `xml:"Key"`
			VersionID string `xml:"VersionId"`
		} `xml:"DeleteMarker"`
		IsTruncated         bool   `xml:"IsTruncated"`
		NextKeyMarker       string `xml:"NextKeyMarker"`
		NextVersionIdMarker string `xml:"NextVersionIdMarker"`
	}
	if err := xml.Unmarshal(payload, &parsed); err != nil {
		return nil, "", "", false, fmt.Errorf("S3 ListObjectVersions: %w", err)
	}
	versions := make([]objectVersion, 0, len(parsed.Versions)+len(parsed.DeleteMarkers))
	for _, item := range parsed.Versions {
		if item.Key != "" {
			versions = append(versions, objectVersion{key: item.Key, versionID: item.VersionID})
		}
	}
	for _, item := range parsed.DeleteMarkers {
		if item.Key != "" {
			versions = append(versions, objectVersion{key: item.Key, versionID: item.VersionID})
		}
	}
	return versions, parsed.NextKeyMarker, parsed.NextVersionIdMarker, parsed.IsTruncated, nil
}

func (c *AWSClient) abortMultipartUploads(bucket, prefix string) error {
	return c.runS3MarkerPages(bucket, "multipart listing did not advance", "multipart listing exceeded",
		func(keyMarker, uploadMarker string) (int, string, string, bool, error) {
			uploads, nextKey, nextUpload, truncated, err := c.listMultipartUploads(bucket, prefix, keyMarker, uploadMarker)
			if err != nil {
				return 0, "", "", false, err
			}
			for _, upload := range uploads {
				if err := c.abortMultipartUpload(bucket, upload.key, upload.uploadID); err != nil && !isS3NoSuchBucket(err) {
					return 0, "", "", false, err
				}
			}
			return len(uploads), nextKey, nextUpload, truncated, nil
		})
}

func (c *AWSClient) runS3MarkerPages(
	bucket string,
	stallLabel string,
	exceedLabel string,
	page func(keyMarker, secondMarker string) (itemCount int, nextKey, nextMarker string, truncated bool, err error),
) error {
	keyMarker, secondMarker := "", ""
	for pageNum := 0; pageNum < s3EmptyMaxPages; pageNum++ {
		itemCount, nextKey, nextMarker, truncated, err := page(keyMarker, secondMarker)
		if err != nil {
			if isS3NoSuchBucket(err) {
				return err
			}
			if isS3Unsupported(err) {
				return nil
			}
			return err
		}
		if !truncated {
			return nil
		}
		if itemCount == 0 || (nextKey == "" && nextMarker == "") || (nextKey == keyMarker && nextMarker == secondMarker) {
			return fmt.Errorf("bucket %s %s", bucket, stallLabel)
		}
		keyMarker, secondMarker = nextKey, nextMarker
		if pageNum == s3EmptyMaxPages-1 {
			return fmt.Errorf("bucket %s %s %d pages", bucket, exceedLabel, s3EmptyMaxPages)
		}
	}
	return fmt.Errorf("bucket %s %s %d pages", bucket, exceedLabel, s3EmptyMaxPages)
}

type multipartUpload struct {
	key      string
	uploadID string
}

func (c *AWSClient) listMultipartUploads(bucket, prefix, keyMarker, uploadMarker string) ([]multipartUpload, string, string, bool, error) {
	query := url.Values{"uploads": {""}}
	if prefix != "" {
		query.Set("prefix", prefix)
	}
	if keyMarker != "" {
		query.Set("key-marker", keyMarker)
	}
	if uploadMarker != "" {
		query.Set("upload-id-marker", uploadMarker)
	}
	req, err := http.NewRequest(http.MethodGet, c.bucketURL(bucket)+"?"+query.Encode(), http.NoBody)
	if err != nil {
		return nil, "", "", false, err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return nil, "", "", false, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, "", "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readS3ListBody(resp.Body)
	if err != nil {
		return nil, "", "", false, err
	}
	if resp.StatusCode == http.StatusNotFound || isS3ErrorCode(payload, "NoSuchBucket") {
		return nil, "", "", false, fmt.Errorf("AWS S3 NoSuchBucket: %s", strings.TrimSpace(string(payload)))
	}
	if resp.StatusCode >= 300 {
		return nil, "", "", false, fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
	}
	var parsed struct {
		Uploads []struct {
			Key      string `xml:"Key"`
			UploadID string `xml:"UploadId"`
		} `xml:"Upload"`
		IsTruncated        bool   `xml:"IsTruncated"`
		NextKeyMarker      string `xml:"NextKeyMarker"`
		NextUploadIdMarker string `xml:"NextUploadIdMarker"`
	}
	if err := xml.Unmarshal(payload, &parsed); err != nil {
		return nil, "", "", false, fmt.Errorf("S3 ListMultipartUploads: %w", err)
	}
	uploads := make([]multipartUpload, 0, len(parsed.Uploads))
	for _, item := range parsed.Uploads {
		if item.Key != "" && item.UploadID != "" {
			uploads = append(uploads, multipartUpload{key: item.Key, uploadID: item.UploadID})
		}
	}
	return uploads, parsed.NextKeyMarker, parsed.NextUploadIdMarker, parsed.IsTruncated, nil
}

func (c *AWSClient) abortMultipartUpload(bucket, key, uploadID string) error {
	req, err := http.NewRequest(http.MethodDelete, c.objectURL(bucket, key)+"?uploadId="+url.QueryEscape(uploadID), http.NoBody)
	if err != nil {
		return err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, s3ListResponseLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode < 300 || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
}

func (c *AWSClient) deleteObject(bucket, key, versionID string) error {
	target := c.objectURL(bucket, key)
	if versionID != "" {
		target += "?versionId=" + url.QueryEscape(versionID)
	}
	req, err := http.NewRequest(http.MethodDelete, target, http.NoBody)
	if err != nil {
		return err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, s3ListResponseLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode < 300 || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
}

func (c *AWSClient) deleteBucketRequest(bucket string) error {
	req, err := http.NewRequest(http.MethodDelete, c.bucketURL(bucket), http.NoBody)
	if err != nil {
		return err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, s3ListResponseLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode < 300 {
		return nil
	}
	if resp.StatusCode == http.StatusNotFound || isS3ErrorCode(payload, "NoSuchBucket") {
		return fmt.Errorf("AWS S3 NoSuchBucket: %s", strings.TrimSpace(string(payload)))
	}
	return fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
}

func (c *AWSClient) bucketURL(bucket string) string {
	if endpoint := strings.TrimRight(c.Endpoint, "/"); endpoint != "" {
		return endpoint + "/" + bucket
	}
	region := c.region()
	host := fmt.Sprintf("%s.s3.%s.amazonaws.com", bucket, region)
	if region == "us-east-1" {
		host = fmt.Sprintf("%s.s3.amazonaws.com", bucket)
	}
	return "https://" + host
}

func (c *AWSClient) objectURL(bucket, key string) string {
	escaped := strings.ReplaceAll(url.PathEscape(key), "%2F", "/")
	return c.bucketURL(bucket) + "/" + escaped
}

func isS3NoSuchBucket(err error) bool {
	return err != nil && strings.Contains(err.Error(), "NoSuchBucket")
}

func isS3Unsupported(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "AWS S3 405") || strings.Contains(msg, "NotImplemented") || strings.Contains(msg, "MethodNotAllowed")
}

func isS3ErrorCode(payload []byte, code string) bool {
	var parsed struct {
		Code string `xml:"Code"`
	}
	if err := xml.Unmarshal(payload, &parsed); err != nil {
		return false
	}
	return parsed.Code == code
}

func (c *AWSClient) iamListAccessKeys(userName string) ([]string, error) {
	payload, err := c.iamCall(url.Values{"Action": {iamActionListAccessKeys}, "UserName": {userName}, "Version": {iamAPIVersion}})
	if err != nil {
		return nil, err
	}
	// IAM lists the keys as <member> elements inside AccessKeyMetadata, as every IAM server answers.
	var parsed struct {
		Result struct {
			Keys []struct {
				AccessKeyID string `xml:"AccessKeyId"`
			} `xml:"AccessKeyMetadata>member"`
		} `xml:"ListAccessKeysResult"`
	}
	if err := xml.Unmarshal(payload, &parsed); err != nil {
		return nil, fmt.Errorf("IAM ListAccessKeys: %w", err)
	}
	ids := make([]string, 0, len(parsed.Result.Keys))
	for _, key := range parsed.Result.Keys {
		if key.AccessKeyID != "" {
			ids = append(ids, key.AccessKeyID)
		}
	}
	return ids, nil
}

func (c *AWSClient) iamDeleteAccessKey(userName, accessKeyID string) error {
	_, err := c.iamCall(url.Values{"Action": {iamActionDeleteAccessKey}, "UserName": {userName}, "AccessKeyId": {accessKeyID}, "Version": {iamAPIVersion}})
	return err
}

func (c *AWSClient) iamDeleteUserPolicy(userName string) error {
	_, err := c.iamCall(url.Values{"Action": {iamActionDeleteUserPolicy}, "UserName": {userName}, "PolicyName": {"geass-bucket"}, "Version": {iamAPIVersion}})
	return err
}

func (c *AWSClient) iamDeleteUser(userName string) error {
	_, err := c.iamCall(url.Values{"Action": {iamActionDeleteUser}, "UserName": {userName}, "Version": {iamAPIVersion}})
	return err
}

func (c *AWSClient) iamCreateUser(userName string) error {
	_, err := c.iamCall(url.Values{"Action": {iamActionCreateUser}, "UserName": {userName}, "Version": {iamAPIVersion}})
	if err == nil || isIAMAlreadyExists(err) {
		return nil
	}
	return err
}

func (c *AWSClient) iamPutUserPolicy(userName string, buckets []string) error {
	type statement struct {
		Effect   string   `json:"Effect"`
		Action   []string `json:"Action"`
		Resource []string `json:"Resource"`
	}
	type document struct {
		Version   string      `json:"Version"`
		Statement []statement `json:"Statement"`
	}
	policy := document{Version: "2012-10-17"}
	for _, bucket := range buckets {
		policy.Statement = append(policy.Statement,
			statement{
				Effect:   "Allow",
				Action:   c.bucketActions(),
				Resource: []string{"arn:aws:s3:::" + bucket},
			},
			statement{
				Effect:   "Allow",
				Action:   c.objectActions(),
				Resource: []string{"arn:aws:s3:::" + bucket + "/*"},
			},
		)
	}
	payload, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	_, err = c.iamCall(url.Values{
		"Action":         {iamActionPutUserPolicy},
		"UserName":       {userName},
		"PolicyName":     {"geass-bucket"},
		"PolicyDocument": {string(payload)},
		"Version":        {"2010-05-08"},
	})
	return err
}

func (c *AWSClient) iamCreateAccessKey(userName string) (string, string, error) {
	payload, err := c.iamCall(url.Values{"Action": {iamActionCreateAccessKey}, "UserName": {userName}, "Version": {iamAPIVersion}})
	if err != nil {
		return "", "", err
	}
	var parsed struct {
		Result struct {
			AccessKey struct {
				AccessKeyID     string `xml:"AccessKeyId"`
				SecretAccessKey string `xml:"SecretAccessKey"`
			} `xml:"AccessKey"`
		} `xml:"CreateAccessKeyResult"`
	}
	if err := xml.Unmarshal(payload, &parsed); err != nil {
		return "", "", fmt.Errorf("IAM CreateAccessKey: %w", err)
	}
	if parsed.Result.AccessKey.AccessKeyID == "" || parsed.Result.AccessKey.SecretAccessKey == "" {
		return "", "", fmt.Errorf("IAM CreateAccessKey did not return credentials")
	}
	return parsed.Result.AccessKey.AccessKeyID, parsed.Result.AccessKey.SecretAccessKey, nil
}

func (c *AWSClient) iamCall(values url.Values) ([]byte, error) {
	body := []byte(values.Encode())
	endpoint := strings.TrimRight(c.IAMEndpoint, "/")
	if endpoint == "" {
		endpoint = "https://iam.amazonaws.com"
	}
	req, err := http.NewRequest(http.MethodPost, endpoint+"/", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	region := "us-east-1"
	if err := c.signWithRegion(req, body, "iam", region); err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, s3ListResponseLimit)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 300 {
		return payload, nil
	}
	code, message := iamError(payload)
	if code != "" {
		return payload, fmt.Errorf("AWS IAM %s: %s", code, message)
	}
	return payload, fmt.Errorf("AWS IAM %s: %s", resp.Status, strings.TrimSpace(string(payload)))
}

func iamError(payload []byte) (code, message string) {
	var parsed struct {
		Error struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		} `xml:"Error"`
	}
	if err := xml.Unmarshal(payload, &parsed); err != nil {
		return "", ""
	}
	return parsed.Error.Code, parsed.Error.Message
}

func isIAMAlreadyExists(err error) bool {
	return err != nil && strings.Contains(err.Error(), "EntityAlreadyExists")
}

func isIAMNoSuchEntity(err error) bool {
	return err != nil && strings.Contains(err.Error(), "NoSuchEntity")
}

func iamUserName(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	b.WriteString("geass-")
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := b.String()
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func (c *AWSClient) ensurePathStyleBucket(bucket string) error {
	endpoint := strings.TrimRight(c.Endpoint, "/")
	req, err := http.NewRequest(http.MethodPut, endpoint+"/"+bucket, http.NoBody)
	if err != nil {
		return err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, s3ListResponseLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode < 300 || resp.StatusCode == http.StatusConflict {
		return nil
	}
	return fmt.Errorf("object store %s: %s", resp.Status, strings.TrimSpace(string(payload)))
}

// SignAWSRequest signs a request with AWS Signature Version 4 for a service and region, using an access key. The
// compute provider for EC2 uses it, so that signing exists once. sessionToken is empty for an IAM user's key; for
// temporary credentials (sts:AssumeRole) it is the token that comes with the key pair, and the request carries it as
// X-Amz-Security-Token, signed.
func SignAWSRequest(req *http.Request, payload []byte, accessKey, secretKey, sessionToken, service, region string) error {
	return (&AWSClient{AccessKey: accessKey, SecretKey: secretKey, SessionToken: sessionToken}).signWithRegion(req, payload, service, region)
}

func (c *AWSClient) sign(req *http.Request, payload []byte, service string) error {
	return c.signWithRegion(req, payload, service, c.region())
}

func (c *AWSClient) signWithRegion(req *http.Request, payload []byte, service, region string) error {
	return c.signAt(req, payload, service, region, time.Now().UTC())
}

// signAt is signWithRegion at a given moment, so that a test can fix the clock and compare with a known signature.
func (c *AWSClient) signAt(req *http.Request, payload []byte, service, region string, now time.Time) error {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(payload)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("Host", req.URL.Host)

	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", strings.ToLower(req.URL.Host), payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	if c.SessionToken != "" {
		// Temporary credentials: the token is sent and signed. Header names are signed in alphabetical order, and
		// x-amz-security-token comes after x-amz-date.
		req.Header.Set("X-Amz-Security-Token", c.SessionToken)
		canonicalHeaders += "x-amz-security-token:" + c.SessionToken + "\n"
		signedHeaders += ";x-amz-security-token"
	}
	canonicalRequest := strings.Join([]string{
		req.Method,
		path,
		req.URL.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")
	signingKey := awsSigningKey(c.SecretKey, dateStamp, region, service)
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
	req.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.AccessKey, credentialScope, signedHeaders, signature,
	))
	return nil
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(value))
	return mac.Sum(nil)
}

func awsSigningKey(secret, date, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), date)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}

// ErrObjectNotFound says that the bucket has no object under the key, which is not the same as the bucket being unreadable.
var ErrObjectNotFound = errors.New("no such object")

// GetObject reads one object, up to limit bytes. An object over the limit is an error and not a short read: it is for the small
// files Geass writes itself, never for a backup.
func (c *AWSClient) GetObject(bucket, key string, limit int64) ([]byte, error) {
	if strings.TrimSpace(bucket) == "" || strings.Trim(key, "/") == "" {
		return nil, fmt.Errorf("bucket and key are required to read an object")
	}
	req, err := http.NewRequest(http.MethodGet, c.objectURL(bucket, key), http.NoBody)
	if err != nil {
		return nil, err
	}
	if err := c.sign(req, nil, "s3"); err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, limit)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound && isS3ErrorCode(payload, "NoSuchKey"):
		return nil, ErrObjectNotFound
	case resp.StatusCode == http.StatusNotFound && isS3ErrorCode(payload, "NoSuchBucket"):
		return nil, fmt.Errorf("AWS S3 NoSuchBucket: %s", strings.TrimSpace(string(payload)))
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
	}
	return payload, nil
}

// PutObject writes one small object, signed whole. It is for the files Geass writes itself, such as the record of what a
// database's backups are of; a backup is uploaded by the tool that makes it.
func (c *AWSClient) PutObject(bucket, key string, body []byte) error {
	if strings.TrimSpace(bucket) == "" || strings.Trim(key, "/") == "" {
		return fmt.Errorf("bucket and key are required to write an object")
	}
	req, err := http.NewRequest(http.MethodPut, c.objectURL(bucket, key), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if err := c.sign(req, body, "s3"); err != nil {
		return err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := readHTTPBody(resp.Body, s3ListResponseLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
	}
	return nil
}

// ListFolders names the folders directly under prefix, each with its trailing slash and the whole prefix in front: under
// "shop/" it finds "shop/orders-1a2b3c4d/". An empty prefix is the top of the bucket. Objects that sit directly under the
// prefix are not folders and are not listed.
func (c *AWSClient) ListFolders(bucket, prefix string) ([]string, error) {
	if strings.TrimSpace(bucket) == "" {
		return nil, fmt.Errorf("bucket is required to list folders")
	}
	prefix = strings.TrimLeft(prefix, "/")
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	var folders []string
	token := ""
	for page := 0; page < s3EmptyMaxPages; page++ {
		query := url.Values{"list-type": {"2"}, "delimiter": {"/"}}
		if prefix != "" {
			query.Set("prefix", prefix)
		}
		if token != "" {
			query.Set("continuation-token", token)
		}
		req, err := http.NewRequest(http.MethodGet, c.bucketURL(bucket)+"?"+query.Encode(), http.NoBody)
		if err != nil {
			return nil, err
		}
		if err := c.sign(req, nil, "s3"); err != nil {
			return nil, err
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, err
		}
		payload, err := readS3ListBody(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusNotFound || isS3ErrorCode(payload, "NoSuchBucket") {
			return nil, fmt.Errorf("AWS S3 NoSuchBucket: %s", strings.TrimSpace(string(payload)))
		}
		if resp.StatusCode >= 300 {
			return nil, fmt.Errorf("AWS S3 %s: %s", resp.Status, strings.TrimSpace(string(payload)))
		}
		var parsed struct {
			CommonPrefixes []struct {
				Prefix string `xml:"Prefix"`
			} `xml:"CommonPrefixes"`
			IsTruncated           bool   `xml:"IsTruncated"`
			NextContinuationToken string `xml:"NextContinuationToken"`
		}
		if err := xml.Unmarshal(payload, &parsed); err != nil {
			return nil, fmt.Errorf("S3 ListObjects: %w", err)
		}
		for _, folder := range parsed.CommonPrefixes {
			folders = append(folders, folder.Prefix)
		}
		if !parsed.IsTruncated || parsed.NextContinuationToken == "" {
			return folders, nil
		}
		if parsed.NextContinuationToken == token {
			return nil, fmt.Errorf("bucket %s listing did not advance", bucket)
		}
		token = parsed.NextContinuationToken
	}
	return nil, fmt.Errorf("bucket %s listing exceeded %d pages", bucket, s3EmptyMaxPages)
}
