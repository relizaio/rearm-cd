/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/robfig/cron/v3"
)

type BackupConfig struct {
	Enabled            bool
	Schedule           string
	Prefix             string
	AwsRegion          string
	AwsBucket          string
	AwsAccessKeyId     string
	AwsSecretAccessKey Secret
	EncryptionPassword Secret
}

var backupConfig BackupConfig

// initBackupConfig reads the backup's settings once, when the agent starts.
// The password is not trimmed: it is the configured bytes as written. The
// secrets and the bucket's key id are masked for the life of the process, as a
// backup runs at its schedule, outside any pass.
func initBackupConfig() {
	backupConfig.Enabled = strings.ToLower(os.Getenv("BACKUP_ENABLED")) == "true"
	backupConfig.Schedule = os.Getenv("BACKUP_SCHEDULE")
	backupConfig.Prefix = os.Getenv("BACKUP_PREFIX")
	backupConfig.AwsRegion = os.Getenv("AWS_REGION")
	backupConfig.AwsBucket = os.Getenv("AWS_BUCKET")
	backupConfig.AwsAccessKeyId = os.Getenv("AWS_ACCESS_KEY_ID")
	if backupConfig.AwsAccessKeyId != "" {
		maskInLogsAlways(backupConfig.AwsAccessKeyId)
	}
	backupConfig.AwsSecretAccessKey = secretFromEnv("AWS_SECRET_ACCESS_KEY")
	backupConfig.EncryptionPassword = secretFromEnv("ENCRYPTION_PASSWORD")
}

func StartBackupScheduler() {
	initBackupConfig()
	if !backupConfig.Enabled {
		sugar.Info("Backup is disabled")
		return
	}

	if len(backupConfig.Schedule) == 0 {
		sugar.Error("BACKUP_ENABLED is true but BACKUP_SCHEDULE is not set")
		return
	}
	if len(backupConfig.AwsBucket) == 0 {
		sugar.Error("BACKUP_ENABLED is true but AWS_BUCKET is not set")
		return
	}
	if len(backupConfig.AwsRegion) == 0 {
		sugar.Error("BACKUP_ENABLED is true but AWS_REGION is not set")
		return
	}
	if backupConfig.EncryptionPassword.IsEmpty() {
		sugar.Error("BACKUP_ENABLED is true but ENCRYPTION_PASSWORD is not set")
		return
	}

	c := cron.New()
	_, err := c.AddFunc(backupConfig.Schedule, guardedBackup)
	if err != nil {
		sugar.Error("Failed to parse BACKUP_SCHEDULE cron expression: ", err)
		return
	}
	c.Start()
	sugar.Info("Backup scheduler started with schedule: ", backupConfig.Schedule)
}

// archivePasswordVariable is the variable of the one openssl process that
// holds the archive password. Its name is visible in the process list, its
// value is not.
const archivePasswordVariable = "BACKUP_ARCHIVE_PASSWORD"

// putBackupObject sends the file to the bucket. It is a variable so that a
// test can put a recorder in its place.
var putBackupObject = func(ctx context.Context, provider aws.CredentialsProvider, region, bucket, key, filePath string) error {
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion(region),
		config.WithCredentialsProvider(provider))
	if err != nil {
		return err
	}

	client := s3.NewFromConfig(cfg)

	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &bucket,
		Key:    &key,
		Body:   file,
	})
	return err
}

// guardedBackup runs one backup on the scheduler's goroutine and catches a
// panic inside it, where it would end the process: one error line with the
// panic's text (through the output rule) and the stack. The next scheduled
// backup runs as usual.
func guardedBackup() {
	defer func() {
		if v := recover(); v != nil {
			sugar.Errorw("backup ended by an internal error",
				"panic", shown(fmt.Sprint(v)),
				"stack", string(debug.Stack()))
		}
	}()
	runBackup()
}

func runBackup() {
	sugar.Info("Starting workspace backup")
	timestamp := time.Now().UTC().Format("20060102-150405")
	// Each run stages its two files in a directory of its own (mode 0700),
	// removed on every way out.
	stagingDir, err := os.MkdirTemp("", "rearm-cd-backup-")
	if err != nil {
		sugar.Error("Failed to create the staging directory for the backup: ", shown(err.Error()))
		return
	}
	defer os.RemoveAll(stagingDir)
	tarFile := filepath.Join(stagingDir, "workspace.tar.gz")
	encFile := tarFile + ".enc"

	res, err := run(newCommand(TarApp, "-czf").plain(tarFile).words("-C", "/app", "workspace").build())
	if err != nil {
		sugar.Error("Failed to create tar.gz of workspace: ", err, " stderr: ", res.Stderr)
		return
	}
	sugar.Info("Created backup archive")

	// The password reaches openssl through the environment of this one
	// process, with exactly the bytes configured.
	res, err = run(newCommand(OpensslApp, "enc", "-aes-256-cbc", "-a", "-pbkdf2", "-iter", "600000", "-salt", "-pass", "env:"+archivePasswordVariable).
		words("-in").plain(tarFile).
		words("-out").plain(encFile).
		secretEnv(archivePasswordVariable, backupConfig.EncryptionPassword).
		build())
	if err != nil {
		sugar.Error("Failed to encrypt backup: ", err, " stderr: ", res.Stderr)
		return
	}
	sugar.Info("Encrypted backup")

	s3Key := backupConfig.Prefix + "rearmcd-workspace-backup-" + timestamp + ".tar.gz.enc"
	if len(backupConfig.Prefix) > 0 && !strings.HasSuffix(backupConfig.Prefix, "/") {
		s3Key = backupConfig.Prefix + "-rearmcd-workspace-backup-" + timestamp + ".tar.gz.enc"
	}

	err = uploadToS3(encFile, s3Key)
	if err != nil {
		sugar.Error("Failed to upload backup to S3: ", shown(err.Error()))
		return
	}
	sugar.Info("Backup uploaded to s3://", backupConfig.AwsBucket, "/", s3Key)
	sugar.Info("Backup completed successfully")
}

func uploadToS3(filePath string, key string) error {
	return putBackupObject(context.TODO(),
		AWSCredentials(backupConfig.AwsAccessKeyId, backupConfig.AwsSecretAccessKey),
		backupConfig.AwsRegion, backupConfig.AwsBucket, key, filePath)
}
