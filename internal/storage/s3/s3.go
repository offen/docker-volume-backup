// Copyright 2022 - offen.software <hioffen@posteo.de>
// SPDX-License-Identifier: MPL-2.0

package s3

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/ec2rolecreds"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	tmtypes "github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/offen/docker-volume-backup/internal/errwrap"
	"github.com/offen/docker-volume-backup/internal/storage"
)

const (
	defaultEndpoint        = "s3.amazonaws.com"
	defaultRegion          = "us-east-1"
	minPartSize      int64 = 16 * 1024 * 1024
	maxUploadParts   int64 = 10000
	maxDeleteObjects       = 1000
)

type s3Storage struct {
	*storage.StorageBackend
	client       *s3.Client
	bucket       string
	storageClass string
	partSize     int64
}

// Config contains values that define the configuration of a S3 backend.
type Config struct {
	Endpoint         string
	AccessKeyID      string
	SecretAccessKey  string
	IamRoleEndpoint  string
	EndpointProto    string
	EndpointInsecure bool
	RemotePath       string
	BucketName       string
	StorageClass     string
	PartSize         int64
	BucketLookup     string
	CACert           *x509.Certificate
}

// NewStorageBackend creates and initializes a new S3 storage backend.
func NewStorageBackend(opts Config, logFunc storage.Log) (storage.Backend, error) {
	ctx := context.Background()

	var creds aws.CredentialsProvider
	if opts.AccessKeyID != "" && opts.SecretAccessKey != "" {
		creds = credentials.NewStaticCredentialsProvider(
			opts.AccessKeyID,
			opts.SecretAccessKey,
			"",
		)
	} else if opts.IamRoleEndpoint != "" {
		// Prefer container or web identity credentials when those are set.
		if !hasContainerOrWebIdentityCredentials() {
			creds = ec2rolecreds.New(func(o *ec2rolecreds.Options) {
				o.Client = imds.New(imds.Options{Endpoint: opts.IamRoleEndpoint})
			})
		}
	} else {
		return nil, errwrap.Wrap(nil, "AWS_S3_BUCKET_NAME is defined, but no credentials were provided")
	}

	secure := opts.EndpointProto == "https"
	var usePathStyle bool
	switch opts.BucketLookup {
	case "dns", "virtual":
		usePathStyle = false
	case "path":
		usePathStyle = true
	case "auto":
		usePathStyle = !isVirtualHostSupported(opts.Endpoint, opts.BucketName, secure)
	default:
		return nil, errwrap.Wrap(nil, fmt.Sprintf("unknown AWS_S3_BUCKET_LOOKUP value: %s", opts.BucketLookup))
	}

	if opts.EndpointInsecure && !secure {
		return nil, errwrap.Wrap(nil, "AWS_ENDPOINT_INSECURE = true is only meaningful for https")
	}
	httpClient := awshttp.NewBuildableClient().WithTransportOptions(func(tr *http.Transport) {
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		if opts.EndpointInsecure {
			tr.TLSClientConfig.InsecureSkipVerify = true
		} else if opts.CACert != nil {
			rootCAs, err := x509.SystemCertPool()
			if err != nil {
				rootCAs = x509.NewCertPool()
			}
			rootCAs.AddCert(opts.CACert)
			tr.TLSClientConfig.RootCAs = rootCAs
		}
	})

	loadOpts := []func(*config.LoadOptions) error{
		config.WithHTTPClient(httpClient),
		// Only send checksums when required, since many S3 compatible providers reject the defaults.
		config.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		config.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	}
	if creds != nil {
		loadOpts = append(loadOpts, config.WithCredentialsProvider(creds))
	}
	cfg, err := config.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, errwrap.Wrap(err, "error loading aws config")
	}

	clientOpts := func(o *s3.Options) {
		o.UsePathStyle = usePathStyle
		// AWS requires Content-MD5 for uploads to buckets with Object Lock enabled (#727).
		o.APIOptions = append(o.APIOptions, smithyhttp.AddContentChecksumMiddleware)
		if opts.Endpoint != defaultEndpoint || !secure {
			o.BaseEndpoint = aws.String(fmt.Sprintf("%s://%s", opts.EndpointProto, opts.Endpoint))
		}
	}

	// Look up the bucket region unless AWS_REGION is set.
	if cfg.Region == "" {
		cfg.Region = defaultRegion
		region, err := bucketRegion(ctx, s3.NewFromConfig(cfg, clientOpts), opts.BucketName)
		if err != nil {
			logFunc(storage.LogLevelWarning, "S3", "Could not look up the region of bucket `%s`, falling back to %s: %v", opts.BucketName, defaultRegion, err)
		} else {
			cfg.Region = region
		}
	}

	return &s3Storage{
		StorageBackend: &storage.StorageBackend{
			DestinationPath: opts.RemotePath,
			Log:             logFunc,
		},
		client:       s3.NewFromConfig(cfg, clientOpts),
		bucket:       opts.BucketName,
		storageClass: opts.StorageClass,
		partSize:     opts.PartSize,
	}, nil
}

// Name returns the name of the storage backend
func (v *s3Storage) Name() string {
	return "S3"
}

// Copy copies the given file to the S3 storage backend.
func (b *s3Storage) Copy(file string) error {
	_, name := path.Split(file)

	f, err := os.Open(file)
	if err != nil {
		return errwrap.Wrap(err, "error reading the local file")
	}
	defer func() { _ = f.Close() }()

	srcFileInfo, err := f.Stat()
	if err != nil {
		return errwrap.Wrap(err, "error reading the local file")
	}

	partSize := optimalPartSize(srcFileInfo.Size(), b.partSize)
	uploader := transfermanager.New(b.client, func(o *transfermanager.Options) {
		o.PartSizeBytes = partSize
		o.MultipartUploadThreshold = partSize
		o.Concurrency = 4
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	})

	if _, err := uploader.UploadObject(context.Background(), &transfermanager.UploadObjectInput{
		Bucket:       aws.String(b.bucket),
		Key:          aws.String(path.Join(b.DestinationPath, name)),
		Body:         f,
		ContentType:  aws.String("application/tar+gzip"),
		StorageClass: tmtypes.StorageClass(b.storageClass),
	}); err != nil {
		return errwrap.Wrap(err, "error uploading backup to remote storage")
	}

	b.Log(storage.LogLevelInfo, b.Name(), "Uploaded a copy of backup `%s` to bucket `%s`.", file, b.bucket)

	return nil
}

// Prune rotates away backups according to the configuration and provided deadline for the S3 storage backend.
func (b *s3Storage) Prune(deadline time.Time, pruningPrefix string) (*storage.PruneStats, error) {
	ctx := context.Background()
	paginator := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(b.bucket),
		Prefix: aws.String(b.ObjectPrefix(pruningPrefix)),
	})

	var matches []types.ObjectIdentifier
	var lenCandidates int
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, errwrap.Wrap(err, "error looking up candidates from remote storage")
		}
		for _, candidate := range page.Contents {
			lenCandidates++
			if candidate.LastModified != nil && candidate.LastModified.Before(deadline) {
				matches = append(matches, types.ObjectIdentifier{Key: candidate.Key})
			}
		}
	}

	stats := &storage.PruneStats{
		Total:  uint(lenCandidates),
		Pruned: uint(len(matches)),
	}

	pruneErr := b.DoPrune(b.Name(), len(matches), lenCandidates, deadline, func() error {
		var removeErrors []error
		for batch := range slices.Chunk(matches, maxDeleteObjects) {
			out, err := b.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
				Bucket: aws.String(b.bucket),
				Delete: &types.Delete{Objects: batch, Quiet: aws.Bool(true)},
			})
			if err != nil {
				removeErrors = append(removeErrors, errwrap.Wrap(err, "error removing objects from remote storage"))
				continue
			}
			for _, e := range out.Errors {
				removeErrors = append(removeErrors, fmt.Errorf(
					"error removing object %s: [Message]: '%s', [Code]: %s",
					aws.ToString(e.Key), aws.ToString(e.Message), aws.ToString(e.Code),
				))
			}
		}
		if len(removeErrors) != 0 {
			return errors.Join(removeErrors...)
		}
		return nil
	})

	return stats, pruneErr
}

// optimalPartSize returns the upload part size in bytes.
func optimalPartSize(fileSize, configuredMB int64) int64 {
	if configuredMB > 0 && fileSize > configuredMB*1024*1024 {
		return configuredMB * 1024 * 1024
	}
	smallest := (fileSize + maxUploadParts - 1) / maxUploadParts
	return max(minPartSize, (smallest+minPartSize-1)/minPartSize*minPartSize)
}

// isVirtualHostSupported reports whether auto bucket lookup should use virtual host style.
func isVirtualHostSupported(endpoint, bucket string, secure bool) bool {
	if secure && strings.Contains(bucket, ".") {
		return false
	}
	host := strings.ToLower(endpoint)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	isAmazon := strings.HasPrefix(host, "s3") &&
		(strings.HasSuffix(host, ".amazonaws.com") || strings.HasSuffix(host, ".amazonaws.com.cn"))
	return isAmazon || host == "storage.googleapis.com" || strings.HasSuffix(host, "aliyuncs.com")
}

// hasContainerOrWebIdentityCredentials reports whether container or web identity credentials are set.
func hasContainerOrWebIdentityCredentials() bool {
	for _, key := range []string{
		"AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_WEB_IDENTITY_TOKEN_FILE",
	} {
		if os.Getenv(key) != "" {
			return true
		}
	}
	return false
}

// bucketRegion looks up the region of the given bucket.
func bucketRegion(ctx context.Context, client *s3.Client, bucket string) (string, error) {
	out, err := client.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String(bucket)})
	if err == nil {
		switch location := string(out.LocationConstraint); location {
		case "":
			return defaultRegion, nil
		case "EU":
			return "eu-west-1", nil
		default:
			return location, nil
		}
	}

	head, headErr := client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	if headErr == nil && aws.ToString(head.BucketRegion) != "" {
		return aws.ToString(head.BucketRegion), nil
	}
	var respErr *awshttp.ResponseError
	if errors.As(headErr, &respErr) && respErr.Response != nil {
		if region := respErr.Response.Header.Get("X-Amz-Bucket-Region"); region != "" {
			return region, nil
		}
	}
	return "", err
}
