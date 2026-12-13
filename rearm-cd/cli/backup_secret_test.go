package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

// upload is what the recorder in the place of the upload was given.
type upload struct {
	provider           aws.CredentialsProvider
	region, bucket     string
	key, filePath      string
	dirModeAtUpload    os.FileMode
	filesInDirAtUpload []string
}

// withUploadRecorder puts a recorder in the place of the bucket's upload for
// one test. fail, when set, is the error it answers.
func withUploadRecorder(t *testing.T, fail error) *[]upload {
	t.Helper()
	var calls []upload
	orig := putBackupObject
	putBackupObject = func(_ context.Context, p aws.CredentialsProvider, region, bucket, key, filePath string) error {
		u := upload{provider: p, region: region, bucket: bucket, key: key, filePath: filePath}
		if info, err := os.Stat(filepath.Dir(filePath)); err == nil {
			u.dirModeAtUpload = info.Mode().Perm()
		}
		if entries, err := os.ReadDir(filepath.Dir(filePath)); err == nil {
			for _, e := range entries {
				u.filesInDirAtUpload = append(u.filesInDirAtUpload, e.Name())
			}
		}
		calls = append(calls, u)
		return fail
	}
	t.Cleanup(func() { putBackupObject = orig })
	return &calls
}

// T-3850: the password is the bytes configured, in the one variable, and in no
// argument.
func TestTheArchivePasswordIsTheVariableOfTheOpensslProcessWhole(t *testing.T) {
	r := record(t, nil)
	withUploadRecorder(t, nil)
	for _, password := range []string{"MARKER-08", "$x", "a b", "-x", "MARKER-08\n"} {
		r.reset()
		withBackupPassword(t, password)
		runBackup()
		if len(r.cmds) != 2 {
			t.Fatalf("recorded %v", r.cmds)
		}
		c := r.cmds[1]
		if c.Program != OpensslApp {
			t.Fatalf("the second command is %v", c)
		}
		if !reflect.DeepEqual(c.SecretEnvs, []string{"BACKUP_ARCHIVE_PASSWORD"}) {
			t.Fatalf("secret variables %v", c.SecretEnvs)
		}
		if got, ok := lookupEnv(c.Env, "BACKUP_ARCHIVE_PASSWORD"); !ok || got != password {
			t.Fatalf("the variable holds %q, want %q", got, password)
		}
		pass := -1
		for i, a := range c.Args {
			if a == "-pass" {
				pass = i
			}
			if strings.Contains(a, password) && len(password) > 3 {
				t.Fatalf("the password is in the argument %q", a)
			}
		}
		if pass < 0 || c.Args[pass+1] != "env:BACKUP_ARCHIVE_PASSWORD" {
			t.Fatalf("arguments %v", c.Args)
		}
		if _, ok := lookupEnv(c.Env, "ENCRYPTION_PASSWORD"); ok {
			t.Fatal("the agent's own variable reached openssl")
		}
	}
}

// T-3851: the staging directory is the run's own, mode 0700, and gone on
// every way out.
func TestTheStagingDirectoryIsPrivateAndGoneOnEveryWayOut(t *testing.T) {
	cases := []struct {
		name       string
		failTar    bool
		failOpen   bool
		failUpload error
		wantCmds   int
		wantUpload bool
	}{
		{"a run that ends well", false, false, nil, 2, true},
		{"a failing tar", true, false, nil, 1, false},
		{"a failing openssl", false, true, nil, 2, false},
		{"a failing upload", false, false, errors.New("upload refused"), 2, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			var dir string
			var mode os.FileMode
			r := record(t, func(cmd command, _ int) (runResult, error) {
				if cmd.program == TarApp {
					dir = filepath.Dir(cmd.args[1])
					if info, err := os.Stat(dir); err == nil {
						mode = info.Mode().Perm()
					}
					if c.failTar {
						return failWith("", "tar failed")
					}
				}
				if cmd.program == OpensslApp && c.failOpen {
					return failWith("", "openssl failed")
				}
				return runResult{}, nil
			})
			uploads := withUploadRecorder(t, c.failUpload)
			withBackupPassword(t, "MARKER-08")
			backupConfig.Prefix = "pre/"
			runBackup()
			if len(r.cmds) != c.wantCmds {
				t.Fatalf("recorded %v", r.cmds)
			}
			if filepath.Dir(dir) != tmp || !strings.HasPrefix(filepath.Base(dir), "rearm-cd-backup-") || mode != 0o700 {
				t.Fatalf("the staging directory %q had mode %v", dir, mode)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("the staging directory is left: %v", err)
			}
			if c.failTar && len(r.cmds) != 1 {
				t.Fatal("openssl ran after a failing tar")
			}
			if c.wantUpload != (len(*uploads) == 1) {
				t.Fatalf("%d uploads", len(*uploads))
			}
			if c.wantUpload {
				u := (*uploads)[0]
				if u.filePath != filepath.Join(dir, "workspace.tar.gz.enc") {
					t.Fatalf("uploaded file %q", u.filePath)
				}
				if !strings.HasPrefix(u.key, "pre/rearmcd-workspace-backup-") || !strings.HasSuffix(u.key, ".tar.gz.enc") {
					t.Fatalf("object name %q", u.key)
				}
				if u.dirModeAtUpload != 0o700 {
					t.Fatalf("mode at upload %v", u.dirModeAtUpload)
				}
			}
		})
	}
}

// The object's name without a trailing slash in the prefix is as it was.
func TestTheObjectNameKeepsItsPrefixRule(t *testing.T) {
	record(t, nil)
	uploads := withUploadRecorder(t, nil)
	withBackupPassword(t, "MARKER-08")
	backupConfig.Prefix = "pre"
	runBackup()
	if len(*uploads) != 1 || !strings.HasPrefix((*uploads)[0].key, "pre-rearmcd-workspace-backup-") {
		t.Fatalf("%v", *uploads)
	}
}

// T-3853: the configuration holds its secrets as secrets.
func TestTheBackupConfigurationHoldsItsSecretsAsSecrets(t *testing.T) {
	clearSecretSetsForTest()
	t.Cleanup(clearSecretSetsForTest)
	orig := backupConfig
	t.Cleanup(func() { backupConfig = orig })
	t.Setenv("ENCRYPTION_PASSWORD", "MARKER-08\n")
	t.Setenv("AWS_ACCESS_KEY_ID", "MARKER-09")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MARKER-10")
	buf := logToBuffer(t)
	initBackupConfig()
	sugar.Infow("configuration", "config", backupConfig)
	sugar.Infof("%+v %v %#v", backupConfig, backupConfig, backupConfig)
	sugar.Sync()
	// The key id is an identifier and stays a string: it is masked by value
	// where text is logged, not by type.
	for _, text := range []string{fmt.Sprintf("%+v", backupConfig), buf.String()} {
		for _, m := range []string{"MARKER-08", "MARKER-10"} {
			if strings.Contains(text, m) {
				t.Fatalf("%s is in %q", m, text)
			}
		}
	}
	for _, text := range []string{shown(fmt.Sprintf("%+v", backupConfig)), buf.String()} {
		for _, m := range []string{"MARKER-08", "MARKER-09", "MARKER-10"} {
			if strings.Contains(text, m) {
				t.Fatalf("%s is in %q", m, text)
			}
		}
	}
	typ := reflect.TypeOf(BackupConfig{})
	for _, name := range []string{"EncryptionPassword", "AwsSecretAccessKey"} {
		f, _ := typ.FieldByName(name)
		if f.Type != reflect.TypeOf(Secret{}) {
			t.Fatalf("%s has the type %v", name, f.Type)
		}
	}
	if backupConfig.EncryptionPassword.reveal() != "MARKER-08\n" {
		t.Fatalf("the password was changed: %q", backupConfig.EncryptionPassword.reveal())
	}
}

// T-3854: the bucket's pair reaches the AWS library through the one door.
func TestTheUploadGivesTheProviderTheBucketsPair(t *testing.T) {
	uploads := withUploadRecorder(t, nil)
	orig := backupConfig
	t.Cleanup(func() { backupConfig = orig })
	backupConfig = BackupConfig{AwsRegion: "eu-west-1", AwsBucket: "bucket", AwsAccessKeyId: "MARKER-09", AwsSecretAccessKey: NewSecret("MARKER-10")}
	if err := uploadToS3("file.enc", "the-key"); err != nil {
		t.Fatal(err)
	}
	if len(*uploads) != 1 {
		t.Fatalf("%d uploads", len(*uploads))
	}
	u := (*uploads)[0]
	creds, err := u.provider.Retrieve(t.Context())
	if err != nil || creds.AccessKeyID != "MARKER-09" || creds.SecretAccessKey != "MARKER-10" || creds.SessionToken != "" {
		t.Fatalf("%v %v", err, creds.AccessKeyID)
	}
	if u.region != "eu-west-1" || u.bucket != "bucket" || u.key != "the-key" || u.filePath != "file.enc" {
		t.Fatalf("%+v", u)
	}
}

// A failing upload is logged without the pair.
func TestAFailingUploadLogsNoSecret(t *testing.T) {
	clearSecretSetsForTest()
	t.Cleanup(clearSecretSetsForTest)
	t.Setenv("AWS_ACCESS_KEY_ID", "MARKER-09")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MARKER-10")
	t.Setenv("ENCRYPTION_PASSWORD", "MARKER-08")
	orig := backupConfig
	t.Cleanup(func() { backupConfig = orig })
	initBackupConfig()
	record(t, nil)
	withUploadRecorder(t, errors.New("denied for MARKER-09 with MARKER-10"))
	buf := logToBuffer(t)
	runBackup()
	sugar.Sync()
	if strings.Contains(buf.String(), "MARKER-") || !strings.Contains(buf.String(), "Failed to upload") {
		t.Fatalf("the log: %s", buf.String())
	}
}

// T-3857: the backup's three markers are registered for the life of the
// process, and survive each new pass.
func TestTheBackupsSecretsAreMaskedForTheLifeOfTheProcess(t *testing.T) {
	clearSecretSetsForTest()
	t.Cleanup(clearSecretSetsForTest)
	orig := backupConfig
	t.Cleanup(func() { backupConfig = orig })
	t.Setenv("ENCRYPTION_PASSWORD", "MARKER-08")
	t.Setenv("AWS_ACCESS_KEY_ID", "MARKER-09")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MARKER-10")
	initBackupConfig()
	check := func() {
		t.Helper()
		for _, m := range []string{"MARKER-08", "MARKER-09", "MARKER-10"} {
			if got := shown("<" + m + ">"); got != "<[REDACTED]>" {
				t.Fatalf("%s gave %s", m, got)
			}
		}
	}
	check()
	ResetPassSecrets()
	check()
	ResetPassSecrets()
	check()
	if got := shown("upload failed for MARKER-09"); got != "upload failed for [REDACTED]" {
		t.Fatalf("%s", got)
	}
}
