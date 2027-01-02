package appconfig

import (
	"errors"
	"path/filepath"
	"regexp"
	"time"

	platform "github.com/Zubrium/core/v3/presentation/lib"
)

var replicaTargetID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

type FileBlocksConfig struct {
	BlockBytes int `yaml:"block_bytes"`
	MaxBlocks  int `yaml:"max_blocks"`
}

type FileReplicationConfig struct {
	Placement string                       `yaml:"placement"`
	Policies  map[string]FileReplicaPolicy `yaml:"policies"`
	Worker    FileRepairConfig             `yaml:"worker"`
	Targets   []FileReplicaTarget          `yaml:"targets"`
}
type FileReplicaPolicy struct {
	Copies  int `yaml:"copies"`
	Minimum int `yaml:"minimum"`
}
type FileRepairConfig struct {
	Concurrency   int    `yaml:"concurrency"`
	ScanBatchSize int    `yaml:"scan_batch_size"`
	LeaseDuration string `yaml:"lease_duration"`
	TaskTimeout   string `yaml:"task_timeout"`
	PollInterval  string `yaml:"poll_interval"`
	ReportTimeout string `yaml:"report_timeout"`
	RetryAfter    string `yaml:"retry_after"`
}
type FileReplicaTarget struct {
	ID            string       `yaml:"id"`
	FailureDomain string       `yaml:"failure_domain"`
	Store         ReplicaStore `yaml:"store"`
}
type ReplicaStore struct {
	Type      string     `yaml:"type"`
	Directory string     `yaml:"directory"`
	S3        *ReplicaS3 `yaml:"s3"`
}
type ReplicaS3 struct {
	Endpoint              string   `yaml:"endpoint"`
	Region                string   `yaml:"region"`
	Bucket                string   `yaml:"bucket"`
	AccessKeyEnv          string   `yaml:"access_key_env"`
	SecretKeyEnv          string   `yaml:"secret_key_env"`
	PathStyle             bool     `yaml:"path_style"`
	AllowInsecureHTTP     bool     `yaml:"allow_insecure_http"`
	InsecureAllowedHosts  []string `yaml:"insecure_allowed_hosts"`
	MultipartPartBytes    int64    `yaml:"multipart_part_bytes"`
	MultipartAbortTimeout string   `yaml:"multipart_abort_timeout"`
	PrivacyPolicy         string   `yaml:"privacy_policy"`
}

func (c Core) resolveFileReplication(getenv func(string) string) (*platform.FileBlockConfig, *platform.FileReplicationConfig, error) {
	invalid := errors.New("invalid Core file replication configuration")
	var blocks *platform.FileBlockConfig
	if c.FileBlocks != nil {
		if c.FileBlocks.BlockBytes < 1 || c.FileBlocks.BlockBytes > 4<<20 || c.FileBlocks.MaxBlocks < 1 || c.FileBlocks.MaxBlocks > 1<<20 {
			return nil, nil, invalid
		}
		blocks = &platform.FileBlockConfig{BlockBytes: c.FileBlocks.BlockBytes, MaxBlocks: c.FileBlocks.MaxBlocks}
	}
	if c.FileReplication == nil {
		return blocks, nil, nil
	}
	if blocks == nil {
		return nil, nil, invalid
	}
	r := c.FileReplication
	classes := map[string]platform.FileClass{"critical": platform.FileCritical, "rebuildable": platform.FileRebuildable, "ephemeral": platform.FileEphemeral}
	if len(r.Policies) != len(classes) || len(r.Targets) > 256 {
		return nil, nil, invalid
	}
	policies := make(map[platform.FileClass]platform.FileReplicaPolicy, len(classes))
	for name, class := range classes {
		p, ok := r.Policies[name]
		if !ok || p.Minimum < 1 || p.Copies < p.Minimum || p.Copies > len(r.Targets) ||
			(class == platform.FileCritical && c.ResilienceProfile != platform.Standalone && p.Minimum < 2) {
			return nil, nil, invalid
		}
		policies[class] = platform.FileReplicaPolicy{Copies: p.Copies, Minimum: p.Minimum}
	}
	w := r.Worker
	if w.Concurrency < 1 || w.Concurrency > 256 || w.ScanBatchSize < 1 || w.ScanBatchSize > 10000 {
		return nil, nil, invalid
	}
	worker := platform.FileRepairWorkerConfig{Concurrency: w.Concurrency, ScanBatchSize: w.ScanBatchSize}
	for _, d := range []struct {
		value  string
		target *time.Duration
	}{
		{w.LeaseDuration, &worker.LeaseDuration}, {w.TaskTimeout, &worker.TaskTimeout}, {w.PollInterval, &worker.PollInterval},
		{w.ReportTimeout, &worker.ReportTimeout}, {w.RetryAfter, &worker.RetryAfter},
	} {
		value, err := time.ParseDuration(d.value)
		if err != nil || value <= 0 {
			return nil, nil, invalid
		}
		*d.target = value
	}
	out := &platform.FileReplicationConfig{Policies: policies, Worker: worker}
	switch r.Placement {
	case "fixed":
	case "hash":
		out.Sharding = &platform.FileShardingConfig{Strategy: "hash"}
	default:
		return nil, nil, invalid
	}
	ids, domains, locations := map[string]bool{}, map[string]bool{}, map[string]bool{}
	if c.ObjectStoreType == "fs" {
		locations["fs:"+filepath.Clean(c.FSDirectory)] = true
	}
	if c.ObjectStoreType == "s3" {
		locations["s3:"+c.S3Endpoint+"\x00"+c.S3Bucket] = true
	}
	for _, target := range r.Targets {
		if !replicaTargetID.MatchString(target.ID) || target.FailureDomain == "" || ids[target.ID] || domains[target.FailureDomain] {
			return nil, nil, invalid
		}
		ids[target.ID], domains[target.FailureDomain] = true, true
		location := ""
		store := platform.ObjectStoreConfig{Type: target.Store.Type, Directory: target.Store.Directory}
		switch target.Store.Type {
		case "fs":
			if !filepath.IsAbs(store.Directory) || filepath.Clean(store.Directory) != store.Directory || target.Store.S3 != nil {
				return nil, nil, invalid
			}
			location = "fs:" + store.Directory
		case "s3":
			s := target.Store.S3
			if store.Directory != "" || s == nil || !envName.MatchString(s.AccessKeyEnv) || !envName.MatchString(s.SecretKeyEnv) {
				return nil, nil, invalid
			}
			accessKey, secretKey := getenv(s.AccessKeyEnv), getenv(s.SecretKeyEnv)
			abort, err := time.ParseDuration(s.MultipartAbortTimeout)
			if err != nil || abort <= 0 || accessKey == "" || secretKey == "" || s.Endpoint == "" || s.Region == "" || s.Bucket == "" ||
				s.MultipartPartBytes < 5<<20 || s.MultipartPartBytes > platform.MaxS3PutObjectBytes ||
				(s.PrivacyPolicy != "public-access-block" && s.PrivacyPolicy != "policy-and-acl") {
				return nil, nil, invalid
			}
			location = "s3:" + s.Endpoint + "\x00" + s.Bucket
			store.S3 = platform.S3Config{Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, AccessKey: accessKey, SecretKey: secretKey,
				PathStyle: s.PathStyle, AllowInsecureHTTP: s.AllowInsecureHTTP, InsecureAllowedHosts: append([]string(nil), s.InsecureAllowedHosts...),
				MultipartPartBytes: s.MultipartPartBytes, MultipartAbortTimeout: abort, PrivacyPolicy: s.PrivacyPolicy}
		default:
			return nil, nil, invalid
		}
		if locations[location] {
			return nil, nil, invalid
		}
		locations[location] = true
		out.Targets = append(out.Targets, platform.FileReplicaTarget{ID: target.ID, FailureDomain: target.FailureDomain, Store: store})
	}
	return blocks, out, nil
}
