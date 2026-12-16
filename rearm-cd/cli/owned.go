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

// The objects the agent owns. The agent keeps the uid of every SealedSecret,
// Secret and Argo CD Application it creates or adopts in a record in the
// deployment's directory, and writes such an object only when the live one
// has the recorded uid: it creates an object that is not there, replaces an
// own SealedSecret or Secret as a whole, applies an own Application with its
// uid, and never merges into an object that is not its own. An object that is
// there without a record is adopted only by the rule of adoptable. The Secret
// the sealed-secrets controller makes is read only when it is controlled by
// the agent's own SealedSecret (awaitUnsealed). This file holds the only code
// that writes one of these kinds; a guard test keeps it so.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// objectKind is a kind of object the agent writes.
type objectKind string

const (
	kindSealedSecret objectKind = "SEALED_SECRET"
	kindSecret       objectKind = "SECRET"
	kindApplication  objectKind = "APPLICATION"
)

// parseObjectKind reads a kind of the record. Another word is not a kind.
func parseObjectKind(text string) (objectKind, bool) {
	switch k := objectKind(text); k {
	case kindSealedSecret, kindSecret, kindApplication:
		return k, true
	}
	return "", false
}

// resource is the full resource name kubectl is given, so that another CRD
// with the same short name is never meant.
func (k objectKind) resource() word {
	switch k {
	case kindSealedSecret:
		return "sealedsecrets.bitnami.com"
	case kindApplication:
		return "applications.argoproj.io"
	}
	return "secret"
}

// display is the kind as Kubernetes names it, for a sentence or a log line.
func (k objectKind) display() string {
	switch k {
	case kindSealedSecret:
		return "SealedSecret"
	case kindApplication:
		return "Application"
	}
	return "Secret"
}

// objectOrigin says how an object came into the record.
type objectOrigin string

const (
	originCreated objectOrigin = "CREATED"
	originAdopted objectOrigin = "ADOPTED"
)

func parseObjectOrigin(text string) (objectOrigin, bool) {
	switch o := objectOrigin(text); o {
	case originCreated, originAdopted:
		return o, true
	}
	return "", false
}

// recordState is what the record said about an object that was refused.
type recordState string

const (
	// recordDiffers: a record names another uid than the live object's.
	recordDiffers recordState = "DIFFERS"
	// recordNone: there is no record and the adoption rule said no.
	recordNone recordState = "NONE"
)

// AdoptionMode is the setting ADOPT_OBJECTS: what an object without a record
// needs to be adopted.
type AdoptionMode string

const (
	// AdoptKnown needs the labels, no other agent's annotation and the
	// workspace's evidence that the deployment was handled before.
	AdoptKnown AdoptionMode = "KNOWN"
	// AdoptLabelled needs the labels and no other agent's annotation only.
	AdoptLabelled AdoptionMode = "LABELLED"
)

// AdoptObjects is the adoption setting of this process.
var AdoptObjects = AdoptKnown

// readAdoptionMode reads ADOPT_OBJECTS in any case of letters. An empty
// text is KNOWN; any other text is KNOWN, with one warning that names no
// value.
func readAdoptionMode(text string) AdoptionMode {
	switch AdoptionMode(strings.ToUpper(strings.TrimSpace(text))) {
	case "", AdoptKnown:
		return AdoptKnown
	case AdoptLabelled:
		return AdoptLabelled
	}
	sugar.Warn("ADOPT_OBJECTS is neither KNOWN nor LABELLED; rearm-cd uses KNOWN")
	return AdoptKnown
}

// The rules of a refusal for an object that is not the agent's own.
const (
	RuleObjectNotOwn Rule = "OBJECT_NOT_OWN"
	RuleSecretNotOwn Rule = "SECRET_NOT_OWN"
)

// ObjectRefusal is the refusal of an entry because an object it needs is not
// the agent's own. It is not an error of the pass.
type ObjectRefusal struct {
	Rule   Rule
	Kind   objectKind
	Record recordState
}

func (e *ObjectRefusal) Error() string {
	return "refused by rule " + string(e.Rule)
}

// IsObjectRefusal says whether err is a refusal for an object that is not own.
func IsObjectRefusal(err error) bool {
	var r *ObjectRefusal
	return errors.As(err, &r)
}

// The file of the record, its bound and its version.
const (
	objectsFile         = "objects.json"
	maxObjectsFileBytes = 64 * 1024
	objectsFileVersion  = 1
)

// uidPattern is a uid as the record and a manifest may hold it.
var uidPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// objectEntry is one object of the record.
type objectEntry struct {
	Kind      objectKind   `json:"kind"`
	Namespace string       `json:"namespace"`
	Name      string       `json:"name"`
	UID       string       `json:"uid"`
	Origin    objectOrigin `json:"origin"`
	At        string       `json:"at"`
}

type objectRecord struct {
	Version int           `json:"version"`
	Objects []objectEntry `json:"objects"`
}

// readRecord reads the record of a directory anew. A directory or a file
// that is not there is an empty record. A file that cannot be read, is too
// large or is not the record counts as no record, and an entry that breaks a
// rule counts as no record for that entry; each is one log line that names
// the path and nothing of the content.
func readRecord(dir string) []objectEntry {
	d, err := openDeployment(dir)
	if err != nil {
		return nil
	}
	defer d.Close()
	if !d.exists(objectsFile) {
		return nil
	}
	data, err := d.readFile(objectsFile, maxObjectsFileBytes)
	if err != nil {
		sugar.Warnw("object record unreadable", "path", dir+objectsFile)
		return nil
	}
	var raw struct {
		Version int `json:"version"`
		Objects []struct {
			Kind      string `json:"kind"`
			Namespace string `json:"namespace"`
			Name      string `json:"name"`
			UID       string `json:"uid"`
			Origin    string `json:"origin"`
			At        string `json:"at"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(data, &raw); err != nil || raw.Version != objectsFileVersion {
		sugar.Warnw("object record unreadable", "path", dir+objectsFile)
		return nil
	}
	var entries []objectEntry
	broken := false
	for _, o := range raw.Objects {
		kind, okKind := parseObjectKind(o.Kind)
		origin, okOrigin := parseObjectOrigin(o.Origin)
		if !okKind || !okOrigin || !uidPattern.MatchString(o.UID) || o.Name == "" || o.Namespace == "" {
			broken = true
			continue
		}
		entries = append(entries, objectEntry{Kind: kind, Namespace: o.Namespace, Name: o.Name, UID: o.UID, Origin: origin, At: o.At})
	}
	if broken {
		sugar.Warnw("object record unreadable", "path", dir+objectsFile)
	}
	return entries
}

// findEntry is the entry of an object by its kind, namespace and name.
func findEntry(entries []objectEntry, kind objectKind, namespace, name string) (objectEntry, bool) {
	for _, e := range entries {
		if e.Kind == kind && e.Namespace == namespace && e.Name == name {
			return e, true
		}
	}
	return objectEntry{}, false
}

// writeRecordEntry puts one entry into the record of a directory, in place
// of the entry of the same object, through a temporary file and a rename.
// Under dry run nothing is written.
func writeRecordEntry(dir string, entry objectEntry) error {
	if DryRun {
		return nil
	}
	entries := readRecord(dir)
	kept := make([]objectEntry, 0, len(entries)+1)
	for _, e := range entries {
		if e.Kind == entry.Kind && e.Namespace == entry.Namespace && e.Name == entry.Name {
			continue
		}
		kept = append(kept, e)
	}
	kept = append(kept, entry)
	data, err := encodeJSON(objectRecord{Version: objectsFileVersion, Objects: kept}, false)
	if err != nil {
		return fmt.Errorf("encode the object record %s: %w", dir+objectsFile, err)
	}
	d, err := ensureDeployment(dir)
	if err != nil {
		return fmt.Errorf("write the object record %s: %w", dir+objectsFile, err)
	}
	defer d.Close()
	if err := d.writeFile(objectsFile, data, 0600); err != nil {
		return fmt.Errorf("write the object record %s: %w", dir+objectsFile, err)
	}
	return nil
}

// objectSpec is one object the agent writes: its kind, namespace and its own
// name (ecr-<name> for that object), the deployment's directory, which holds
// the record and the evidence file of the adoption rule (both handed in by
// the caller and never made from the object's name), whether the labels are
// part of the rule, and the manifest. manifest writes the manifest with the
// given uid (none for a create): to file, or, when file is empty, as the
// returned Secret that kubectl reads from its standard input, shown by label.
// requested, set for a SealedSecret only, writes the manifest of the write
// that asks the controller again: the normal one plus the annotation of the
// ask with the given instant.
type objectSpec struct {
	kind      objectKind
	namespace string
	name      string
	dir       string
	evidence  string
	labelled  bool
	file      string
	label     word
	manifest  func(uid string) (Secret, error)
	requested func(uid, requestedAt string) (Secret, error)
}

// ownedObject is an object of the agent after its write: the uid, and the
// generation of a SealedSecret, and the spec it was written by, which the
// wait for the controller writes again when it asks. An empty uid is an
// object that a dry run did not create.
type ownedObject struct {
	kind       objectKind
	namespace  string
	name       string
	uid        string
	generation int64
	dir        string
	spec       *objectSpec
}

// clusterObject is what decodeClusterObject reads of an object.
type clusterObject struct {
	UID                string
	Generation         int64
	Labels             map[string]string
	Annotations        map[string]string
	OwnerReferences    []ownerReference
	HasStatus          bool
	ObservedGeneration int64
	Synced             conditionStatus
	SyncedMessage      string
	Data               map[string]Secret
}

// ownerReference is one owner reference of an object.
type ownerReference struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	UID        string `json:"uid"`
	Controller *bool  `json:"controller"`
}

// conditionStatus is the status of a condition: True, False, or another word.
type conditionStatus string

const (
	conditionTrue  conditionStatus = "True"
	conditionFalse conditionStatus = "False"
)

// The outputs of a write: the uid and, after the stroke, the generation.
const (
	outputUIDAndGeneration word = "--output=jsonpath={.metadata.uid}/{.metadata.generation}"
	outputUID              word = "--output=jsonpath={.metadata.uid}"
)

// readObject asks the cluster for one object by its kind, namespace and name.
// Its text is a secret and is never logged. An exit status other than 0 is an
// error; status 0 and no output is an object that is not there. A limit of 0
// is the agent's time limit.
func readObject(kind objectKind, namespace, name string, limit time.Duration) (clusterObject, bool, error) {
	res, err := run(newCommand(KubectlApp, "get", kind.resource()).
		opt("--namespace", namespace).
		words("--ignore-not-found", "--output=json").
		values(name).
		secretOutput().
		limit(limit).
		build())
	if err != nil {
		return clusterObject{}, false, NewPhaseError("", fmt.Errorf("the %s could not be read", kind.display()), "", res.Stderr)
	}
	obj, there, err := decodeClusterObject(res.Secret)
	if err != nil {
		return clusterObject{}, false, NewPhaseError("", fmt.Errorf("the %s could not be read: %w", kind.display(), err), "", "")
	}
	if there && !uidPattern.MatchString(obj.UID) {
		return clusterObject{}, false, NewPhaseError("", fmt.Errorf("the %s in the cluster has no valid uid", kind.display()), "", "")
	}
	return obj, there, nil
}

// adoptable is the adoption rule for an object that is there without a
// record. A1: the two labels, reliza.io/name equal to the object's own name
// (not for the watcher's Secret, which carries none). A2: no annotation of
// another agent's namespace. A3, with KNOWN only: the evidence file in the
// deployment's directory.
func adoptable(spec objectSpec, live clusterObject) bool {
	if spec.labelled && (live.Labels["reliza.io/type"] != "cdresource" || live.Labels["reliza.io/name"] != spec.name) {
		return false
	}
	if ns, ok := live.Annotations[agentNamespaceAnnotation]; ok && ns != RearmCdNamespace {
		return false
	}
	if AdoptObjects == AdoptKnown && !regularFileInDeployment(spec.dir, spec.evidence) {
		return false
	}
	return true
}

// ensureObject makes the object of spec the agent's own and writes it: read;
// not there: create and record; there with the recorded uid: write; there
// with a record of another uid: refused; there without a record: adopted by
// the rule of adoptable and written, or refused. A write over an own object
// that fails is tried once more from the read.
func ensureObject(spec objectSpec) (ownedObject, error) {
	objectCountsMu.Lock()
	before := passObjectCounts
	objectCountsMu.Unlock()
	owned, retry, err := ensureObjectOnce(spec)
	if err != nil && retry {
		// The object is counted once, by the try that decides.
		objectCountsMu.Lock()
		passObjectCounts = before
		objectCountsMu.Unlock()
		owned, _, err = ensureObjectOnce(spec)
	}
	return owned, err
}

// ensureObjectOnce is one try of ensureObject; retry says that the write over
// an own object failed.
func ensureObjectOnce(spec objectSpec) (ownedObject, bool, error) {
	live, there, err := readObject(spec.kind, spec.namespace, spec.name, 0)
	if err != nil {
		return ownedObject{}, false, err
	}
	if !there {
		owned, err := createObject(spec)
		return owned, false, err
	}
	entry, recorded := findEntry(readRecord(spec.dir), spec.kind, spec.namespace, spec.name)
	switch {
	case recorded && entry.UID == live.UID:
		countObject(func(c *objectCounts) { c.Own++ })
	case recorded:
		countObject(func(c *objectCounts) { c.Refused++; c.Mismatched++ })
		return ownedObject{}, false, &ObjectRefusal{Rule: RuleObjectNotOwn, Kind: spec.kind, Record: recordDiffers}
	case !adoptable(spec, live):
		countObject(func(c *objectCounts) { c.Refused++ })
		return ownedObject{}, false, &ObjectRefusal{Rule: RuleObjectNotOwn, Kind: spec.kind, Record: recordNone}
	default:
		if err := writeRecordEntry(spec.dir, newEntry(spec, live.UID, originAdopted)); err != nil {
			return ownedObject{}, false, err
		}
		sugar.Infow("object adopted", "kind", string(spec.kind), "namespace", escapeText(spec.namespace), "name", escapeText(spec.name))
		countObject(func(c *objectCounts) { c.Adopted++ })
	}
	owned, err := writeOwnObject(spec, live)
	return owned, err != nil, err
}

// newEntry is the record entry of an object, at the agent's clock in UTC.
func newEntry(spec objectSpec, uid string, origin objectOrigin) objectEntry {
	return objectEntry{
		Kind:      spec.kind,
		Namespace: spec.namespace,
		Name:      spec.name,
		UID:       uid,
		Origin:    origin,
		At:        clockNow().UTC().Format(time.RFC3339),
	}
}

// withManifest adds the --filename of a spec: its file, or - for the standard
// input with the manifest as the secret input.
func (spec objectSpec) withManifest(b *commandBuilder, manifest Secret) *commandBuilder {
	if spec.file == "" {
		return b.words("--filename=-").secretInput(manifest, spec.label)
	}
	return b.opt("--filename", spec.file)
}

// createObject creates the object of spec from a manifest without a uid and
// records the uid of the answer. A create fails when an object of the name is
// there, and nothing is ever merged into it. Under dry run the create is
// logged, nothing is recorded, and the object has no uid.
func createObject(spec objectSpec) (ownedObject, error) {
	manifest, err := spec.manifest("")
	if err != nil {
		return ownedObject{}, err
	}
	b := spec.withManifest(newCommand(KubectlApp, "create"), manifest)
	if spec.kind == kindApplication {
		b = b.words("--save-config=true", outputUID)
	} else {
		b = b.words(outputUIDAndGeneration)
	}
	res, err := runMutating(b.build())
	if err != nil {
		return ownedObject{}, NewPhaseError("", fmt.Errorf("the %s could not be created: %w", spec.kind.display(), err), res.Stdout, res.Stderr)
	}
	if DryRun {
		countObject(func(c *objectCounts) { c.Created++ })
		return ownedObject{kind: spec.kind, namespace: spec.namespace, name: spec.name, dir: spec.dir, spec: &spec}, nil
	}
	uid, generation, err := writeAnswer(spec.kind, res.Stdout)
	if err != nil {
		return ownedObject{}, err
	}
	if err := writeRecordEntry(spec.dir, newEntry(spec, uid, originCreated)); err != nil {
		return ownedObject{}, err
	}
	countObject(func(c *objectCounts) { c.Created++ })
	return ownedObject{kind: spec.kind, namespace: spec.namespace, name: spec.name, uid: uid, generation: generation, dir: spec.dir, spec: &spec}, nil
}

// writeOwnObject writes an own object with its uid in the manifest: a
// SealedSecret or a Secret is replaced as a whole, an Application is applied.
// The API server refuses a write whose uid is not the live object's, so an
// object swapped since the read is never changed. Never with --force.
func writeOwnObject(spec objectSpec, live clusterObject) (ownedObject, error) {
	manifest, err := spec.manifest(live.UID)
	if err != nil {
		return ownedObject{}, err
	}
	var b *commandBuilder
	if spec.kind == kindApplication {
		b = spec.withManifest(newCommand(KubectlApp, "apply"), manifest).words(outputUID)
	} else {
		b = spec.withManifest(newCommand(KubectlApp, "replace"), manifest).words(outputUIDAndGeneration)
	}
	res, err := runMutating(b.build())
	if err != nil {
		return ownedObject{}, NewPhaseError("", fmt.Errorf("the %s could not be written: %w", spec.kind.display(), err), res.Stdout, res.Stderr)
	}
	owned := ownedObject{kind: spec.kind, namespace: spec.namespace, name: spec.name, uid: live.UID, generation: live.Generation, dir: spec.dir, spec: &spec}
	if DryRun {
		return owned, nil
	}
	uid, generation, err := writeAnswer(spec.kind, res.Stdout)
	if err != nil {
		return ownedObject{}, err
	}
	if uid != live.UID {
		return ownedObject{}, NewPhaseError("", fmt.Errorf("the %s written has another uid than the one read", spec.kind.display()), "", "")
	}
	owned.generation = generation
	return owned, nil
}

// writeAnswer reads the uid and, for a SealedSecret, the generation that a
// create or a write printed.
func writeAnswer(kind objectKind, out string) (string, int64, error) {
	uid, rest, _ := strings.Cut(strings.TrimSpace(out), "/")
	if !uidPattern.MatchString(uid) {
		return "", 0, NewPhaseError("", fmt.Errorf("the cluster answered no valid uid for the %s", kind.display()), "", "")
	}
	if kind != kindSealedSecret {
		return uid, 0, nil
	}
	generation, err := strconv.ParseInt(rest, 10, 64)
	if err != nil || generation < 1 {
		return "", 0, NewPhaseError("", fmt.Errorf("the cluster answered no generation for the %s", kind.display()), "", "")
	}
	return uid, generation, nil
}

// noSecret is the empty Secret of a result that holds none.
var noSecret Secret

// errNoSealedSecretInDryRun ends an entry's pass under dry run when its
// SealedSecret is not there: nothing can be waited for.
var errNoSealedSecretInDryRun = errors.New("DRY_RUN: no sealed secret yet")

// The failures of the wait for the controller, in fixed words.
var (
	errChangedByAnother     = errors.New("the sealed secret was changed by another writer during the pass")
	errControllerCannotOpen = errors.New("the sealed-secrets controller could not open the sealed secret")
	errEcrSecretInTheWay    = errors.New("a Secret that rearm-cd wrote for an ECR registry stands in the way, delete it once")
	errNoLoginOrPassword    = errors.New("the Secret holds no login or no password")
)

// The fixed texts of the wait's log lines: a controller that writes no
// status, the write that asks the controller again, and a wait that ran out
// while the status stayed behind, with the README passage it points to.
const (
	noStatusMessage     = "sealed-secrets controller writes no status"
	askedAgainMessage   = "sealed secret written again for the controller"
	statusBehindMessage = "sealed-secrets controller status stayed behind"
	statusBehindSee     = "README, Objects ReARM CD owns, When the status stays behind"
)

// noStatusLogged keeps the line of a controller that writes no status to
// once per process.
var noStatusLogged = new(sync.Once)

// pollState is what one poll of the wait saw when it did not end the wait.
type pollState int

const (
	// pollAccepted: the Secret was accepted.
	pollAccepted pollState = iota
	// pollWaiting: wait, for a reason that asks for nothing.
	pollWaiting
	// pollStatusBehind: the status is behind the generation the agent wrote.
	pollStatusBehind
	// pollSecretMissing: the status confirms the generation as synced, or
	// there is none, and no Secret of the name is there.
	pollSecretMissing
	// pollFailedWithoutSecret: the status reports a failure for the
	// generation and no Secret of the name is there; the poll's error is the
	// failure, which an ask may still answer.
	pollFailedWithoutSecret
	// pollReadFailed: a read of the poll failed; the poll's error is the
	// read's. A read cut by the wait's own limit is taken as the limit.
	pollReadFailed
)

// pollResult is one poll of the wait: what it saw, the SealedSecret it read,
// and with pollAccepted the login and the password.
type pollResult struct {
	state    pollState
	sealed   clusterObject
	login    string
	password Secret
}

// awaitUnsealed waits, one second between polls and for at most
// unsealWaitLimit, until the sealed-secrets controller has made the Secret of
// the agent's own SealedSecret from the generation the agent wrote, and, when
// read is set, takes the login and the password from that Secret, read once
// as one object. The Secret is accepted only when its controlling owner
// reference names the agent's SealedSecret by its uid. No message of the
// controller decides anything: refused or failed is decided on the Secret's
// owner reference.
//
// Once per wait the agent asks the controller again, by writing its own
// SealedSecret once more with the annotation of the ask, when no Secret of
// the name is there and either the status confirms the generation as synced
// (or there is none) unsealAskAgainAfter into the wait, or the status reports
// a failure for the generation, at once. A wait that ends at the limit while
// its last poll saw the status behind logs one warning that names the state.
// A read that fails once the limit is reached was cut by the wait's own limit:
// the wait ends as at the limit, judged by the last whole poll.
func awaitUnsealed(owned ownedObject, read bool) (string, Secret, error) {
	if owned.uid == "" && DryRun {
		sugar.Info(errNoSealedSecretInDryRun.Error())
		return "", noSecret, errNoSealedSecretInDryRun
	}
	sugar.Debug("Waiting for the sealed-secrets controller: ", owned.name, " in namespace: ", owned.namespace)
	limit := unsealWaitLimit
	if ceiling := commandTimeout(); ceiling < limit {
		limit = ceiling
	}
	start := clockNow()
	asked := false
	var last pollResult
	for {
		remaining := limit - clockNow().Sub(start)
		if remaining <= 0 {
			if last.state == pollStatusBehind {
				sugar.Warnw(statusBehindMessage,
					"namespace", escapeText(owned.namespace),
					"name", escapeText(owned.name),
					"generation", last.sealed.Generation,
					"observedGeneration", last.sealed.ObservedGeneration,
					"see", statusBehindSee)
			}
			return "", noSecret, NewPhaseError(PhaseSecrets, fmt.Errorf("timed out after %s waiting for the sealed-secrets controller", limitText(limit)), "", "")
		}
		result, err := pollUnsealed(owned, read, remaining)
		if err != nil && result.state == pollReadFailed && clockNow().Sub(start) >= limit {
			// The read got the time that was left and was cut by the end of
			// the wait: the wait timed out (3.6), with the warning when the
			// last whole poll saw the status behind.
			continue
		}
		last = result
		ask := !asked && owned.spec != nil && owned.spec.requested != nil && remaining > time.Second &&
			(result.state == pollFailedWithoutSecret ||
				result.state == pollSecretMissing && clockNow().Sub(start) >= unsealAskAgainAfter)
		switch {
		case ask:
			asked = true
			generation, err := askAgain(owned, result.sealed)
			if err != nil {
				return "", noSecret, err
			}
			owned.generation = generation
		case err != nil:
			return "", noSecret, err
		case result.state == pollAccepted:
			return result.login, result.password, nil
		}
		waitBeforeRetry(time.Second)
	}
}

// askAgain writes the agent's own SealedSecret once more, by the spec it was
// written by, with the annotation of the ask under spec.template.metadata and
// the recorded uid, so that the controller acts on it; it returns the
// generation of the write. Nothing is deleted and the record is unchanged.
func askAgain(owned ownedObject, sealed clusterObject) (int64, error) {
	requestedAt := clockNow().UTC().Format(time.RFC3339)
	spec := *owned.spec
	spec.manifest = func(uid string) (Secret, error) { return owned.spec.requested(uid, requestedAt) }
	written, err := writeOwnObject(spec, clusterObject{UID: owned.uid, Generation: sealed.Generation})
	if err != nil {
		return 0, withPhase(err, PhaseSecrets)
	}
	sugar.Infow(askedAgainMessage, "namespace", escapeText(owned.namespace), "name", escapeText(owned.name))
	return written.generation, nil
}

// pollUnsealed is one poll of awaitUnsealed.
func pollUnsealed(owned ownedObject, read bool, remaining time.Duration) (pollResult, error) {
	sealed, there, err := readObject(kindSealedSecret, owned.namespace, owned.name, remaining)
	if err != nil {
		return pollResult{state: pollReadFailed}, withPhase(err, PhaseSecrets)
	}
	if !there || sealed.UID != owned.uid {
		return pollResult{}, &ObjectRefusal{Rule: RuleObjectNotOwn, Kind: kindSealedSecret, Record: recordDiffers}
	}
	if sealed.Generation != owned.generation {
		return pollResult{}, NewPhaseError(PhaseSecrets, errChangedByAnother, "", "")
	}
	result := pollResult{state: pollWaiting, sealed: sealed}
	noStatus := !sealed.HasStatus
	if noStatus {
		noStatusLogged.Do(func() { sugar.Warn(noStatusMessage) })
	} else {
		if sealed.ObservedGeneration != sealed.Generation {
			result.state = pollStatusBehind
			return result, nil
		}
		switch sealed.Synced {
		case conditionTrue:
		case conditionFalse:
			state, err := controllerFailed(owned, sealed, remaining)
			if state != pollWaiting {
				result.state = state
			}
			return result, err
		default:
			return result, nil
		}
	}
	secret, there, err := readObject(kindSecret, owned.namespace, owned.name, remaining)
	if err != nil {
		return pollResult{state: pollReadFailed}, withPhase(err, PhaseSecrets)
	}
	if !there {
		result.state = pollSecretMissing
		return result, nil
	}
	if !controlledBy(secret, owned) {
		if noStatus {
			return result, nil
		}
		return pollResult{}, &ObjectRefusal{Rule: RuleSecretNotOwn, Kind: kindSecret}
	}
	result.state = pollAccepted
	if !read {
		return result, nil
	}
	login, password, err := credentialsOf(secret)
	if err != nil {
		return pollResult{}, err
	}
	result.login, result.password = login, password
	return result, nil
}

// controllerFailed is the answer to a controller that reports a failure for
// the generation the agent wrote: a Secret of the name that the SealedSecret
// does not control is refused (one the agent recorded as its own plain Secret
// of the ECR path is a failure that names the hand step); otherwise the
// controller could not open it, with the condition's message as the detail.
// The state is pollFailedWithoutSecret when no Secret of the name is there,
// so that the wait may ask the controller again before it takes the failure,
// pollReadFailed when the Secret could not be read, and pollWaiting otherwise.
func controllerFailed(owned ownedObject, sealed clusterObject, remaining time.Duration) (pollState, error) {
	secret, there, err := readObject(kindSecret, owned.namespace, owned.name, remaining)
	if err != nil {
		return pollReadFailed, withPhase(err, PhaseSecrets)
	}
	if there && !controlledBy(secret, owned) {
		if entry, ok := findEntry(readRecord(owned.dir), kindSecret, owned.namespace, owned.name); ok && entry.UID == secret.UID {
			return pollWaiting, NewPhaseError(PhaseSecrets, errEcrSecretInTheWay, "", "")
		}
		return pollWaiting, &ObjectRefusal{Rule: RuleSecretNotOwn, Kind: kindSecret}
	}
	if !there {
		return pollFailedWithoutSecret, NewPhaseError(PhaseSecrets, errControllerCannotOpen, "", sealed.SyncedMessage)
	}
	return pollWaiting, NewPhaseError(PhaseSecrets, errControllerCannotOpen, "", sealed.SyncedMessage)
}

// controlledBy says whether the first owner reference of the Secret with
// controller true names the agent's SealedSecret by kind, name and uid.
func controlledBy(secret clusterObject, owned ownedObject) bool {
	for _, ref := range secret.OwnerReferences {
		if ref.Controller == nil || !*ref.Controller {
			continue
		}
		return ref.APIVersion == "bitnami.com/v1alpha1" && ref.Kind == "SealedSecret" && ref.Name == owned.name && ref.UID == owned.uid
	}
	return false
}

// credentialsOf takes username and password of an accepted Secret: the login
// decoded and trimmed, the password a Secret, trimmed. Nothing else of the
// Secret is read. A value that is not base64, and an empty login or password,
// are failures.
func credentialsOf(secret clusterObject) (string, Secret, error) {
	login, err := loginFromBase64(secret.Data["username"])
	if err != nil {
		return "", noSecret, NewPhaseError(PhaseSecrets, errors.New("the repository secret could not be decoded"), "", "")
	}
	password, err := secretFromBase64(secret.Data["password"])
	if err != nil {
		return "", noSecret, NewPhaseError(PhaseSecrets, errors.New("the repository secret could not be decoded"), "", "")
	}
	password = password.Trimmed()
	if login == "" || password.IsEmpty() {
		return "", noSecret, NewPhaseError(PhaseSecrets, errNoLoginOrPassword, "", "")
	}
	return login, password, nil
}

// objectCounts are the counts of the line objects checked.
type objectCounts struct {
	Own, Created, Adopted, Refused, Mismatched int
}

var (
	objectCountsMu   sync.Mutex
	passObjectCounts objectCounts
	lastObjectCounts *objectCounts
)

func countObject(change func(*objectCounts)) {
	objectCountsMu.Lock()
	change(&passObjectCounts)
	objectCountsMu.Unlock()
}

// ResetObjectCounts starts the counts of a pass.
func ResetObjectCounts() {
	objectCountsMu.Lock()
	passObjectCounts = objectCounts{}
	objectCountsMu.Unlock()
}

// The fixed texts of the warning of a record that no longer matches.
const (
	noRecordMatchesMessage = "no recorded object matches the cluster"
	noRecordMatchesSee     = "README, Objects ReARM CD owns, After a restore"
)

// LogObjectsChecked writes the line objects checked on the first pass of a
// process and whenever a count changes. When no recorded object was found
// with its uid and at least two were found with another, one warning names
// that state and the README passage.
func LogObjectsChecked() {
	objectCountsMu.Lock()
	counts := passObjectCounts
	unchanged := lastObjectCounts != nil && *lastObjectCounts == counts
	lastObjectCounts = &counts
	objectCountsMu.Unlock()
	if unchanged {
		return
	}
	sugar.Infow("objects checked",
		"own", counts.Own,
		"created", counts.Created,
		"adopted", counts.Adopted,
		"refused", counts.Refused,
		"mismatched", counts.Mismatched,
		"adoption", string(AdoptObjects))
	if counts.Own == 0 && counts.Mismatched >= 2 {
		sugar.Warnw(noRecordMatchesMessage, "mismatched", counts.Mismatched, "see", noRecordMatchesSee)
	}
}

// objectNotOwnMessage is the fixed sentence of rule OBJECT_NOT_OWN for a kind.
func objectNotOwnMessage(kind objectKind) string {
	article := "A "
	if kind == kindApplication {
		article = "An "
	}
	return "refused by rearm-cd before anything was written, rule OBJECT_NOT_OWN. " + article + kind.display() +
		" with the name this deployment needs exists in the namespace where rearm-cd keeps its secrets," +
		" and rearm-cd has no record of having made it. It was not read and not changed." +
		" The deployment is left as it runs." +
		" Before removing or adopting that object, see objects ReARM CD owns in the rearm-cd README."
}

// secretNotOwnMessage is the fixed sentence of rule SECRET_NOT_OWN.
const secretNotOwnMessage = "refused by rearm-cd before any credentials are used, rule SECRET_NOT_OWN." +
	" A Secret with the name this deployment needs exists and was not made by the sealed-secrets controller from the SealedSecret of rearm-cd." +
	" Its content was not used and no credentials were sent anywhere. The deployment is left as it runs." +
	" Remove that Secret and the controller makes the right one."

// ReportObjectRefusal writes the line object refused and buffers the report
// of a refusal for an object that is not own. The key and the namespace
// identify the entry; the message is a fixed sentence. Any other error is
// left alone and false is returned.
func ReportObjectRefusal(key, namespace, phase string, err error) bool {
	var r *ObjectRefusal
	if !errors.As(err, &r) {
		return false
	}
	fields := []interface{}{
		"key", escapeText(key),
		"namespace", escapeText(namespace),
		"rule", string(r.Rule),
		"kind", string(r.Kind),
	}
	message := secretNotOwnMessage
	if r.Rule == RuleObjectNotOwn {
		fields = append(fields, "record", string(r.Record))
		message = objectNotOwnMessage(r.Kind)
	}
	sugar.Warnw("object refused", fields...)
	recordRefusalSentence(key, namespace, phase, message)
	return true
}
