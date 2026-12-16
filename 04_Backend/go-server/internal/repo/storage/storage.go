// Package storage hands out upload links: S3-compatible presigned PUTs (Cloudflare R2, MinIO)
// or, without S3_* settings, links to the server's own database fallback.
package storage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/frtank1/eventmap/backend/internal/usecase"
	"github.com/frtank1/eventmap/backend/internal/usecase/media"
)

// enc is RFC 3986 encoding of one value, as SigV4 wants (Kotlin: URLEncoder plus fixes).
func enc(v string) string {
	return strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(v), "+", "%20"), "%7E", "~")
}

// encodePath encodes each segment and keeps the slashes.
func encodePath(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = enc(p)
	}
	return strings.Join(parts, "/")
}

// S3 signs PUT links with AWS Signature V4 in the query string (UNSIGNED-PAYLOAD, signed header
// host), path-style: <endpoint>/<bucket>/<key>, valid 15 minutes. No AWS SDK, as in Kotlin.
type S3 struct {
	Endpoint, Region, Bucket, AccessKey, SecretKey, PublicBase string
	Now                                                        func() time.Time
}

var _ usecase.Storage = (*S3)(nil)

// NewS3 returns nil when S3 is not configured.
func NewS3(endpoint, region, bucket, accessKey, secretKey, publicBase string) *S3 {
	if endpoint == "" || bucket == "" || accessKey == "" || secretKey == "" {
		return nil
	}
	if region == "" {
		region = "auto"
	}
	return &S3{strings.TrimRight(endpoint, "/"), region, bucket, accessKey, secretKey, strings.TrimRight(publicBase, "/"), time.Now}
}

func (s *S3) PublicURL(key string) string {
	if s.PublicBase != "" {
		return s.PublicBase + "/" + encodePath(key)
	}
	return s.Endpoint + "/" + s.Bucket + "/" + encodePath(key)
}

func (s *S3) PresignPut(key, _ string) string {
	return Presign("PUT", s.Endpoint, "/"+s.Bucket+"/"+encodePath(key), s.Region, s.AccessKey, s.SecretKey, 900, s.Now().UTC())
}

func hmacSHA(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// Presign is the SigV4 query-string signature for one request (exported for the AWS test vector).
func Presign(method, endpoint, canonicalURI, region, accessKey, secretKey string, expires int, now time.Time) string {
	amzDate, day := now.Format("20060102T150405Z"), now.Format("20060102")
	scope := day + "/" + region + "/s3/aws4_request"
	params := map[string]string{
		"X-Amz-Algorithm": "AWS4-HMAC-SHA256", "X-Amz-Credential": accessKey + "/" + scope, "X-Amz-Date": amzDate,
		"X-Amz-Expires": strconv.Itoa(expires), "X-Amz-SignedHeaders": "host",
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = enc(k) + "=" + enc(params[k])
	}
	query := strings.Join(q, "&")
	u, _ := url.Parse(endpoint)
	canonical := strings.Join([]string{method, canonicalURI, query, "host:" + u.Host + "\n", "host", "UNSIGNED-PAYLOAD"}, "\n")
	sum := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(sum[:])}, "\n")
	key := hmacSHA(hmacSHA(hmacSHA(hmacSHA([]byte("AWS4"+secretKey), day), region), "s3"), "aws4_request")
	return endpoint + canonicalURI + "?" + query + "&X-Amz-Signature=" + hex.EncodeToString(hmacSHA(key, toSign))
}

// DB is the fallback: PUT {base}/media/upload/{key}?exp&sig (HMAC, 15 minutes), GET {base}/media/files/{key}.
// Free Postgres has 1 GB: for tests and demos; production is R2.
type DB struct {
	Base, Secret string
	Now          func() time.Time
}

var _ usecase.Storage = (*DB)(nil)

func (d *DB) PresignPut(key, _ string) string {
	exp := d.Now().Add(media.UploadTTL).UnixMilli()
	return strings.TrimRight(d.Base, "/") + "/media/upload/" + encodePath(key) + "?exp=" + strconv.FormatInt(exp, 10) +
		"&sig=" + media.SignUpload(key, exp, d.Secret)
}

func (d *DB) PublicURL(key string) string {
	return strings.TrimRight(d.Base, "/") + "/media/files/" + encodePath(key)
}
