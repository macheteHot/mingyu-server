package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func testTrack(t *testing.T, st *Store, lib int64, id, title string) {
	t.Helper()
	seedTrack(t, st, Track{
		ID: id, LibraryID: int(lib), Title: title, SortTitle: title, Duration: 120,
		Suffix: "m4a", ContentType: "audio/mp4", FilePath: id + ".m4a", DownloadState: "done",
	})
}

func enableHighPrecision(t *testing.T, st *Store) {
	t.Helper()
	if err := st.SetSettings(context.Background(), map[string]string{
		"lyric.gen.enabled": "1",
		"lyric.gen.baseurl": "https://model.example/v1",
		"lyric.gen.model":   "audio-model",
		"lyric.gen.apikey":  "encrypted-key",
	}); err != nil {
		t.Fatalf("enable high precision: %v", err)
	}
}

func TestSaveLyricOriginVersionAndHistory(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	testTrack(t, st, lib, "t1", "Song")

	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Source: "lrclib", Synced: true,
		Content: "[00:01.00]one\n", TranslationState: "none",
	}); err != nil {
		t.Fatalf("save scraped: %v", err)
	}
	first, err := st.Lyric(ctx, "t1")
	if err != nil || first == nil {
		t.Fatalf("lyric = %+v, %v", first, err)
	}
	if first.Origin != LyricOriginScraped || len(first.Version) != 64 {
		t.Fatalf("scraped origin/version = %q %q", first.Origin, first.Version)
	}
	if hist, err := st.LyricHistory(ctx, "t1", 10); err != nil || len(hist) != 0 {
		t.Fatalf("history after first save = %+v, %v", hist, err)
	}

	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Source: "lrclib", Synced: true,
		Content: "[00:01.00]two\n", TranslationState: "pending",
		Translated: true, TranslationOrigin: "translator-x",
	}); err != nil {
		t.Fatalf("save changed scraped: %v", err)
	}
	second, _ := st.Lyric(ctx, "t1")
	if second.Version == first.Version || second.TranslationOrigin != "translator-x" || !second.Translated {
		t.Fatalf("second lyric = %+v (first version %s)", second, first.Version)
	}
	hist, err := st.LyricHistory(ctx, "t1", 10)
	if err != nil || len(hist) != 1 {
		t.Fatalf("history = %+v, %v", hist, err)
	}
	if hist[0].Version != first.Version || hist[0].Content != first.Content || hist[0].Origin != LyricOriginScraped {
		t.Fatalf("history snapshot = %+v", hist[0])
	}
	byID, err := st.LyricVersionByID(ctx, "t1", hist[0].ID)
	if err != nil || byID.Version != first.Version || byID.Content != first.Content {
		t.Fatalf("version by id = %+v, %v", byID, err)
	}
	if _, err := st.LyricVersionByID(ctx, "other", hist[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong track version lookup = %v", err)
	}

	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Source: "manual", Content: "[00:01.00]manual\n",
		ManualBy: "admin-1", TranslationState: "none",
	}); err != nil {
		t.Fatalf("save manual: %v", err)
	}
	manual, _ := st.Lyric(ctx, "t1")
	if manual.Origin != LyricOriginManual || manual.ManualBy != "admin-1" || manual.ManualAt == "" {
		t.Fatalf("manual lyric = %+v", manual)
	}
	if manual.Version == second.Version {
		t.Fatal("manual version did not change")
	}

	// Non-manual saves must not overwrite authoritative manual lyrics.
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Source: "lrclib", Content: "[00:01.00]scraped again\n",
	}); !errors.Is(err, ErrManualLyric) {
		t.Fatalf("overwrite manual err = %v, want ErrManualLyric", err)
	}
	still, _ := st.Lyric(ctx, "t1")
	if still.Origin != LyricOriginManual || still.Content != manual.Content {
		t.Fatalf("manual lyric changed: %+v", still)
	}

	// Another manual edit is allowed and keeps history.
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Origin: LyricOriginManual, Source: "manual",
		Content: "[00:01.00]manual 2\n", ManualBy: "admin-2", TranslationState: "none",
	}); err != nil {
		t.Fatalf("second manual: %v", err)
	}
	hist, _ = st.LyricHistory(ctx, "t1", 10)
	if len(hist) != 3 || hist[0].Content != manual.Content || hist[0].ManualBy != "admin-1" {
		t.Fatalf("history after manual edits = %+v", hist)
	}

	// Explicit versions supplied by internal tests remain usable, while empty
	// versions are always derived from the content hash.
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Origin: LyricOriginManual, Source: "manual", Version: "explicit-v",
		Content: "[00:01.00]manual 3\n",
	}); err != nil {
		t.Fatalf("explicit version save: %v", err)
	}
	if got, _ := st.Lyric(ctx, "t1"); got.Version != "explicit-v" {
		t.Fatalf("explicit version = %q", got.Version)
	}
}

func TestRequestHighPrecisionManualRejectedAndPreserved(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "u1", "alice")
	testTrack(t, st, lib, "t1", "Song")
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Source: "manual", Content: "[00:01.00]manual\n",
		ManualBy: "admin", TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := st.Lyric(ctx, "t1")
	out, err := st.RequestHighPrecisionLyric(ctx, "u1", "t1", before.Version)
	if err != nil {
		t.Fatalf("request manual: %v", err)
	}
	if out.Outcome != "rejected_manual" || out.State != "rejected_manual" {
		t.Fatalf("manual request outcome = %+v", out)
	}
	if out.TaskID != "" || out.IssueID != "" {
		t.Fatalf("manual request created a task/issue: %+v", out)
	}
	tasks, _ := st.ListLyricTasks(ctx, "", 10)
	issues, _ := st.ListLyricIssues(ctx, "", 10)
	if len(tasks) != 0 || len(issues) != 0 {
		t.Fatalf("manual request side effects: tasks=%+v issues=%+v", tasks, issues)
	}
	after, _ := st.Lyric(ctx, "t1")
	if after.Origin != LyricOriginManual || after.Content != before.Content || after.Version != before.Version {
		t.Fatalf("manual lyric changed: %+v", after)
	}
	snap, requested, err := st.LyricRequestSnapshot(ctx, "t1", "u1")
	if err != nil || requested || snap.State != "rejected_manual" {
		t.Fatalf("manual snapshot = %+v requested=%v err=%v", snap, requested, err)
	}
}

func TestRequestHighPrecisionGeneratedReviewAndRefresh(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "u1", "alice")
	seedUser(t, st, "u2", "bob")
	testTrack(t, st, lib, "t1", "Generated Song")
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Origin: LyricOriginGenerated, Source: "generated", Model: "mm-1",
		Content: "[00:01.00]generated\n", TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	l, _ := st.Lyric(ctx, "t1")

	stale, err := st.RequestHighPrecisionLyric(ctx, "u1", "t1", "old-version")
	if err != nil || stale.Outcome != "refresh_required" || stale.State != "refresh_required" || stale.Message == "" {
		t.Fatalf("stale generated request = %+v, %v", stale, err)
	}
	if issues, _ := st.ListLyricIssues(ctx, "", 10); len(issues) != 0 {
		t.Fatalf("stale request opened issue: %+v", issues)
	}

	first, err := st.RequestHighPrecisionLyric(ctx, "u1", "t1", l.Version)
	if err != nil || first.Outcome != "manual_review" || first.State != "manual_review" || first.IssueID == "" {
		t.Fatalf("generated report = %+v, %v", first, err)
	}
	issue, err := st.ManualIssue(ctx, first.IssueID)
	if err != nil || issue.Status != LyricIssueOpen || issue.ReportCount != 1 || issue.Version != l.Version || issue.TrackTitle != "Generated Song" {
		t.Fatalf("issue = %+v, %v", issue, err)
	}
	second, err := st.RequestHighPrecisionLyric(ctx, "u2", "t1", l.Version)
	if err != nil || second.Outcome != "manual_review" || second.IssueID != first.IssueID {
		t.Fatalf("merged report = %+v, %v", second, err)
	}
	issue, _ = st.ManualIssue(ctx, first.IssueID)
	if issue.ReportCount != 2 || !strings.Contains(issue.Reporters, "alice") || !strings.Contains(issue.Reporters, "bob") {
		t.Fatalf("merged issue = %+v", issue)
	}
	// Repeating the same user's report is idempotent for the request log and reports.
	if _, err := st.RequestHighPrecisionLyric(ctx, "u1", "t1", l.Version); err != nil {
		t.Fatal(err)
	}
	var requestRows int
	if err := st.DB().QueryRow(`select count(*) from lyric_generation_request where track_id = 't1' and user_id = 'u1' and issue_id = ?`, first.IssueID).Scan(&requestRows); err != nil {
		t.Fatal(err)
	}
	if requestRows != 1 {
		t.Fatalf("duplicate report request rows = %d, want 1", requestRows)
	}
	issue, _ = st.ManualIssue(ctx, first.IssueID)
	if issue.ReportCount != 2 {
		t.Fatalf("report count after duplicate = %d, want 2", issue.ReportCount)
	}

	snap, requested, err := st.LyricRequestSnapshot(ctx, "t1", "u1")
	if err != nil || !requested || snap.State != "manual_review" || snap.IssueID != first.IssueID {
		t.Fatalf("snapshot after report = %+v requested=%v err=%v", snap, requested, err)
	}

	// Manual upload resolves the active issue and keeps the manual lyric authoritative.
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Source: "manual", Content: "[00:01.00]manual\n", ManualBy: "admin",
		TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	issue, _ = st.ManualIssue(ctx, first.IssueID)
	if issue.Status != LyricIssueResolved {
		t.Fatalf("issue after manual upload = %+v", issue)
	}
}

func TestConcurrentHighPrecisionRequestsCreateOneTask(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	testTrack(t, st, lib, "t1", "Many Requesters")
	const users = 8
	for i := 0; i < users; i++ {
		seedUser(t, st, "u"+string(rune('a'+i)), "user"+string(rune('a'+i)))
	}
	var wg sync.WaitGroup
	errs := make(chan error, users)
	for i := 0; i < users; i++ {
		uid := "u" + string(rune('a'+i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.RequestHighPrecisionLyric(ctx, uid, "t1", "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent request: %v", err)
		}
	}
	tasks, err := st.ListLyricTasks(ctx, "", 10)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	if tasks[0].RequesterCount != users || tasks[0].TrackTitle != "Many Requesters" {
		t.Fatalf("task requesters = %+v", tasks[0])
	}
	if !strings.Contains(tasks[0].Requesters, "usera") || !strings.Contains(tasks[0].Requesters, "userh") {
		t.Fatalf("requester names = %q", tasks[0].Requesters)
	}
	var requestRows int
	if err := st.DB().QueryRow(`select count(*) from lyric_generation_request where track_id = 't1'`).Scan(&requestRows); err != nil {
		t.Fatal(err)
	}
	if requestRows != users {
		t.Fatalf("request rows = %d, want %d", requestRows, users)
	}
}

func TestHighPrecisionApprovalAutoApproveAndModelWait(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "admin", "admin")
	if err := st.SetUserAdmin(ctx, "admin", true); err != nil {
		t.Fatal(err)
	}
	seedUser(t, st, "u1", "regular")
	seedUser(t, st, "u2", "auto")
	if err := st.SetUserLyricApproval(ctx, "u2", false); err != nil {
		t.Fatal(err)
	}
	testTrack(t, st, lib, "t1", "Song")
	testTrack(t, st, lib, "t2", "Auto Song")

	if st.HighPrecisionConfigured(ctx) {
		t.Fatal("model should start unconfigured")
	}
	first, err := st.RequestHighPrecisionLyric(ctx, "u1", "t1", "")
	if err != nil || first.Outcome != "waiting_approval" || first.State != "waiting_approval" || first.TaskID == "" {
		t.Fatalf("regular request = %+v, %v", first, err)
	}
	// Admin request against a waiting task auto-approves the existing task and
	// waits for the model to be enabled.
	adminOut, err := st.RequestHighPrecisionLyric(ctx, "admin", "t1", "")
	if err != nil || adminOut.Outcome != "approved" || adminOut.State != "waiting_model" || adminOut.TaskID != first.TaskID {
		t.Fatalf("admin auto-approve = %+v, %v", adminOut, err)
	}
	task, _ := st.LyricGenerationTask(ctx, first.TaskID)
	if task.Status != LyricTaskQueued || task.RequesterCount != 2 {
		t.Fatalf("task after admin approval = %+v", task)
	}

	// Approval-disabled regular users go straight to the queue.
	autoOut, err := st.RequestHighPrecisionLyric(ctx, "u2", "t2", "")
	if err != nil || autoOut.Outcome != "queued" || autoOut.State != "waiting_model" || autoOut.TaskID == "" {
		t.Fatalf("approval-disabled request = %+v, %v", autoOut, err)
	}
	enableHighPrecision(t, st)
	if !st.HighPrecisionConfigured(ctx) {
		t.Fatal("model should be configured")
	}
	snap, requested, err := st.LyricRequestSnapshot(ctx, "t2", "u2")
	if err != nil || !requested || snap.State != "queued" || snap.TaskID != autoOut.TaskID {
		t.Fatalf("configured snapshot = %+v requested=%v err=%v", snap, requested, err)
	}
	otherSnap, requested, err := st.LyricRequestSnapshot(ctx, "t2", "u1")
	if err != nil || requested || otherSnap.State != "queued" {
		t.Fatalf("other user snapshot = %+v requested=%v err=%v", otherSnap, requested, err)
	}
}

func TestInstrumentalHeuristicOverrideAndPriority(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "admin", "admin")
	if err := st.SetUserAdmin(ctx, "admin", true); err != nil {
		t.Fatal(err)
	}
	seedUser(t, st, "u1", "regular")
	testTrack(t, st, lib, "inst", "Song (伴奏)")
	testTrack(t, st, lib, "notinst", "纯音乐")
	testTrack(t, st, lib, "kara", "Karaoke Version")
	testTrack(t, st, lib, "gen", "伴奏")

	out, err := st.RequestHighPrecisionLyric(ctx, "u1", "inst", "")
	if err != nil || out.Outcome != "suspected_instrumental" || out.State != "suspected_instrumental" || out.TaskID != "" {
		t.Fatalf("heuristic request = %+v, %v", out, err)
	}
	if tasks, _ := st.ListLyricTasks(ctx, "", 10); len(tasks) != 0 {
		t.Fatalf("heuristic created task: %+v", tasks)
	}
	// Admin request bypasses the heuristic and persists not_instrumental.
	adminOut, err := st.RequestHighPrecisionLyric(ctx, "admin", "inst", "")
	if err != nil || adminOut.Outcome != "queued" || adminOut.TaskID == "" {
		t.Fatalf("admin heuristic bypass = %+v, %v", adminOut, err)
	}
	if got, err := st.InstrumentalOverride(ctx, "inst"); err != nil || got != "not_instrumental" {
		t.Fatalf("override = %q, %v", got, err)
	}

	// A persisted not_instrumental override skips the title heuristic.
	if err := st.SetLyricInstrumentalOverride(ctx, "notinst", "not_instrumental", "admin"); err != nil {
		t.Fatal(err)
	}
	normal, err := st.RequestHighPrecisionLyric(ctx, "u1", "notinst", "")
	if err != nil || normal.Outcome != "waiting_approval" || normal.TaskID == "" {
		t.Fatalf("not_instrumental override request = %+v, %v", normal, err)
	}
	if err := st.SetLyricInstrumentalOverride(ctx, "kara", "instrumental", "admin"); err != nil {
		t.Fatal(err)
	}
	if out, err := st.RequestHighPrecisionLyric(ctx, "u1", "kara", ""); err != nil || out.Outcome != "suspected_instrumental" {
		t.Fatalf("instrumental override request = %+v, %v", out, err)
	}
	// AdminQueue ignores the heuristic/override and forces a queued task.
	forced, err := st.AdminQueueHighPrecision(ctx, "admin", "kara")
	if err != nil || forced.Outcome != "queued" || forced.TaskID == "" {
		t.Fatalf("admin force = %+v, %v", forced, err)
	}
	if got, _ := st.InstrumentalOverride(ctx, "kara"); got != "not_instrumental" {
		t.Fatalf("admin force override = %q", got)
	}

	// Generated lyrics take priority over the instrumental title rule.
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "gen", Origin: LyricOriginGenerated, Source: "generated",
		Content: "[00:01.00]generated\n", TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	gen, _ := st.Lyric(ctx, "gen")
	if out, err := st.RequestHighPrecisionLyric(ctx, "u1", "gen", gen.Version); err != nil || out.Outcome != "manual_review" {
		t.Fatalf("generated title priority = %+v, %v", out, err)
	}

	// Manual lyrics reject both requests and forced queueing.
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "inst", Source: "manual", Content: "[00:01.00]manual\n", ManualBy: "admin",
		TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	if out, err := st.AdminQueueHighPrecision(ctx, "admin", "inst"); err != nil || out.Outcome != "rejected_manual" {
		t.Fatalf("admin force on manual = %+v, %v", out, err)
	}

	if err := st.SetLyricInstrumentalOverride(ctx, "gen", "bad", "admin"); err == nil {
		t.Fatal("invalid override accepted")
	}
	if got, err := st.InstrumentalOverride(ctx, "missing"); err != nil || got != "" {
		t.Fatalf("missing override = %q, %v", got, err)
	}
}

func TestFinishLyricTaskStaleAfterManualUploadAndVersionChange(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "admin", "admin")
	if err := st.SetUserAdmin(ctx, "admin", true); err != nil {
		t.Fatal(err)
	}
	testTrack(t, st, lib, "t1", "No Lyric")
	testTrack(t, st, lib, "t2", "Scraped Lyric")
	testTrack(t, st, lib, "t3", "Success")
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t2", Source: "lrclib", Synced: true,
		Content: "[00:01.00]scraped v1\n", TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t3", Source: "lrclib", Synced: true,
		Content: "[00:01.00]old\n", TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}

	// Admin manual upload wins over a processing generation task.
	queued, err := st.AdminQueueHighPrecision(ctx, "admin", "t1")
	if err != nil {
		t.Fatal(err)
	}
	task, track, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || track == nil || task.ID != queued.TaskID || task.Status != LyricTaskProcessing || task.Attempts != 1 {
		t.Fatalf("claimed task = %+v track=%+v err=%v", task, track, err)
	}
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Source: "manual", Content: "[00:01.00]authoritative\n", ManualBy: "admin",
		TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	if t0, _ := st.LyricGenerationTask(ctx, queued.TaskID); t0.Status != LyricTaskSuperseded {
		t.Fatalf("manual upload task status = %q", t0.Status)
	}
	ok, err := st.FinishLyricGenerationTask(ctx, queued.TaskID, Lyric{
		Content: "[00:01.00]model result\n", Translated: true, TranslationOrigin: "model-tr",
	})
	if err != nil || ok {
		t.Fatalf("finish after manual = ok=%v err=%v", ok, err)
	}
	stored, _ := st.Lyric(ctx, "t1")
	if stored.Origin != LyricOriginManual || stored.Content != "[00:01.00]authoritative\n" {
		t.Fatalf("manual lyric overwritten: %+v", stored)
	}

	// A changed base lyric invalidates the in-flight task too.
	saved, err := st.RequestHighPrecisionLyric(ctx, "admin", "t2", "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || claimed == nil || claimed.ID != saved.TaskID {
		t.Fatalf("claim t2 = %+v, %v", claimed, err)
	}
	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t2", Source: "lrclib", Synced: true,
		Content: "[00:01.00]scraped v2\n", TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	ok, err = st.FinishLyricGenerationTask(ctx, claimed.ID, Lyric{Content: "[00:01.00]stale result\n"})
	if err != nil || ok {
		t.Fatalf("finish stale version = ok=%v err=%v", ok, err)
	}
	stored, _ = st.Lyric(ctx, "t2")
	if stored.Content != "[00:01.00]scraped v2\n" || stored.Origin != LyricOriginScraped {
		t.Fatalf("stale result overwrote newer lyric: %+v", stored)
	}
	if t0, _ := st.LyricGenerationTask(ctx, claimed.ID); t0.Status != LyricTaskSuperseded {
		t.Fatalf("stale task status = %q", t0.Status)
	}

	// Successful finish records generated origin/source/model/version and history.
	goodReq, err := st.RequestHighPrecisionLyric(ctx, "admin", "t3", "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, err = st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || claimed == nil || claimed.ID != goodReq.TaskID {
		t.Fatalf("claim t3 = %+v, %v", claimed, err)
	}
	old, _ := st.Lyric(ctx, "t3")
	ok, err = st.FinishLyricGenerationTask(ctx, claimed.ID, Lyric{
		Content: "[00:01.00]generated\n", Model: "mm-1", Translated: true,
		TranslationOrigin: "model-tr", TranslationState: "translated",
	})
	if err != nil || !ok {
		t.Fatalf("finish success = ok=%v err=%v", ok, err)
	}
	generated, _ := st.Lyric(ctx, "t3")
	if generated.Origin != LyricOriginGenerated || generated.Source != LyricOriginGenerated ||
		generated.Model != "mm-1" || generated.TranslationOrigin != "model-tr" ||
		generated.Version == old.Version || len(generated.Version) != 64 {
		t.Fatalf("generated lyric = %+v", generated)
	}
	task, _ = st.LyricGenerationTask(ctx, claimed.ID)
	if task.Status != LyricTaskCompleted || task.ResultVersion != generated.Version || task.Model != "mm-1" ||
		task.StartedAt == "" || task.FinishedAt == "" {
		t.Fatalf("completed task = %+v", task)
	}
	hist, _ := st.LyricHistory(ctx, "t3", 10)
	if len(hist) != 1 || hist[0].Content != old.Content || hist[0].Origin != LyricOriginScraped {
		t.Fatalf("generation history = %+v", hist)
	}
	var reqOutcome string
	if err := st.DB().QueryRow(`select outcome from lyric_generation_request where task_id = ?`, claimed.ID).Scan(&reqOutcome); err != nil {
		t.Fatal(err)
	}
	if reqOutcome != "completed" {
		t.Fatalf("request outcome after completion = %q", reqOutcome)
	}
}

func TestClaimLyricTaskLeaseRetryAndFailure(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "admin", "admin")
	if err := st.SetUserAdmin(ctx, "admin", true); err != nil {
		t.Fatal(err)
	}
	testTrack(t, st, lib, "t1", "Retry")
	testTrack(t, st, lib, "t2", "Lease")

	req1, err := st.AdminQueueHighPrecision(ctx, "admin", "t1")
	if err != nil {
		t.Fatal(err)
	}
	task, track, err := st.ClaimNextLyricTask(ctx, 30*time.Second)
	if err != nil || task == nil || track == nil || task.ID != req1.TaskID {
		t.Fatalf("claim retry task = %+v track=%+v err=%v", task, track, err)
	}
	if task.Attempts != 1 || task.StartedAt == "" || task.LeaseUntil == "" {
		t.Fatalf("claimed fields = %+v", task)
	}
	if err := st.FailLyricGenerationTask(ctx, task.ID, "timeout", "model timeout", true); err != nil {
		t.Fatal(err)
	}
	task, _ = st.LyricGenerationTask(ctx, task.ID)
	if task.Status != LyricTaskQueued || task.ErrorCode != "timeout" || task.NextAttemptAt == "" || task.LeaseUntil != "" {
		t.Fatalf("retried task = %+v", task)
	}
	if next, _, err := st.ClaimNextLyricTask(ctx, time.Minute); err != nil || next != nil {
		t.Fatalf("future retry claimed early: %+v, %v", next, err)
	}
	// Make the backoff due and fail permanently on the next attempt.
	if _, err := st.DB().Exec(`update lyric_generation_task set next_attempt_at = '2000-01-01T00:00:00Z' where id = ?`, task.ID); err != nil {
		t.Fatal(err)
	}
	task, _, err = st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || task.ID != req1.TaskID || task.Attempts != 2 {
		t.Fatalf("second claim = %+v, %v", task, err)
	}
	if err := st.FailLyricGenerationTask(ctx, task.ID, "http_500", "server error", false); err != nil {
		t.Fatal(err)
	}
	task, _ = st.LyricGenerationTask(ctx, task.ID)
	if task.Status != LyricTaskFailed || task.FinishedAt == "" || task.ErrorCode != "http_500" {
		t.Fatalf("failed task = %+v", task)
	}
	var outcome string
	if err := st.DB().QueryRow(`select outcome from lyric_generation_request where task_id = ?`, task.ID).Scan(&outcome); err != nil {
		t.Fatal(err)
	}
	if outcome != "failed" {
		t.Fatalf("failed request outcome = %q", outcome)
	}

	// Lease expiration reclaims a processing task and fails it after 3 attempts.
	req2, err := st.AdminQueueHighPrecision(ctx, "admin", "t2")
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 3; attempt++ {
		claimed, _, err := st.ClaimNextLyricTask(ctx, time.Minute)
		if err != nil || claimed == nil || claimed.ID != req2.TaskID || claimed.Attempts != attempt {
			t.Fatalf("lease claim %d = %+v, %v", attempt, claimed, err)
		}
		if _, err := st.DB().Exec(`update lyric_generation_task set lease_until = '2000-01-01T00:00:00Z' where id = ?`, claimed.ID); err != nil {
			t.Fatal(err)
		}
	}
	if next, _, err := st.ClaimNextLyricTask(ctx, time.Minute); err != nil || next != nil {
		t.Fatalf("exhausted lease task still claimable: %+v, %v", next, err)
	}
	task, _ = st.LyricGenerationTask(ctx, req2.TaskID)
	if task.Status != LyricTaskFailed || task.ErrorCode != "lease_expired" || task.Attempts != 3 {
		t.Fatalf("expired lease task = %+v", task)
	}
}

func TestLyricTaskPreprocessUpdate(t *testing.T) {
	ctx := context.Background()

	st := newTestStore(t)
	for _, col := range []string{"preprocess", "fallback_reason"} {
		var n int
		if err := st.DB().QueryRow(`select count(*) from pragma_table_info('lyric_generation_task') where name = ?`, col).Scan(&n); err != nil || n != 1 {
			t.Fatalf("migrated store column %s count = %d, %v", col, n, err)
		}
	}
	lib := seedLibrary(t, st)
	seedUser(t, st, "admin", "admin")
	if err := st.SetUserAdmin(ctx, "admin", true); err != nil {
		t.Fatal(err)
	}
	testTrack(t, st, lib, "t1", "Processed")
	testTrack(t, st, lib, "t2", "Queued")

	queued, err := st.AdminQueueHighPrecision(ctx, "admin", "t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateLyricTaskPreprocess(ctx, queued.TaskID, "vocals_separated", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("queued task update err = %v, want ErrNotFound", err)
	}
	if _, err := st.AdminQueueHighPrecision(ctx, "admin", "t2"); err != nil {
		t.Fatal(err)
	}

	task, _, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || task == nil || task.ID != queued.TaskID {
		t.Fatalf("claim = %+v, %v", task, err)
	}
	longReason := strings.Repeat("x", 700)
	if err := st.UpdateLyricTaskPreprocess(ctx, task.ID, " source_fallback ", "  "+longReason+"  "); err != nil {
		t.Fatalf("update processing task: %v", err)
	}
	got, err := st.LyricGenerationTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	if got.Preprocess != "source_fallback" {
		t.Fatalf("preprocess = %q", got.Preprocess)
	}
	if got.FallbackReason != strings.Repeat("x", maxLyricFallbackReasonRunes) {
		t.Fatalf("fallback reason length = %d, want %d", len([]rune(got.FallbackReason)), maxLyricFallbackReasonRunes)
	}
	listed, err := st.ListLyricTasks(ctx, "", 10)
	if err != nil || len(listed) != 2 {
		t.Fatalf("tasks = %+v, %v", listed, err)
	}
	found := false
	for _, lt := range listed {
		if lt.ID == task.ID {
			found = true
			if lt.Preprocess != "source_fallback" || lt.FallbackReason != got.FallbackReason {
				t.Fatalf("listed task preprocessing = %+v", lt)
			}
		}
	}
	if !found {
		t.Fatalf("updated task missing from list: %+v", listed)
	}

	if _, err := st.FinishLyricGenerationTask(ctx, task.ID, Lyric{Content: "[00:01.00]done\n"}); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if err := st.UpdateLyricTaskPreprocess(ctx, task.ID, "vocals_separated", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("completed task update err = %v, want ErrNotFound", err)
	}
	final, err := st.LyricGenerationTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("reload task: %v", err)
	}
	if final.Status != LyricTaskCompleted || final.Preprocess != "source_fallback" || final.FallbackReason != got.FallbackReason {
		t.Fatalf("completed task = %+v", final)
	}
}

func TestUserLyricApprovalSetting(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	alice, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatalf("alice: %v", err)
	}
	bob, err := st.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatalf("bob: %v", err)
	}
	if !alice.LyricApprovalRequired || !bob.LyricApprovalRequired {
		t.Fatalf("new users should require approval by default: %+v %+v", alice, bob)
	}
	if err := st.SetUserLyricApproval(ctx, bob.ID, false); err != nil {
		t.Fatal(err)
	}
	got, err := st.UserByID(ctx, bob.ID)
	if err != nil || got.LyricApprovalRequired {
		t.Fatalf("bob after disable = %+v, %v", got, err)
	}
	if err := st.SetUserLyricApproval(ctx, bob.ID, true); err != nil {
		t.Fatal(err)
	}
	byName, err := st.UserByUsername(ctx, "bob")
	if err != nil || !byName.LyricApprovalRequired {
		t.Fatalf("bob by username = %+v, %v", byName, err)
	}
	users, err := st.Users(ctx)
	if err != nil || len(users) != 2 || !users[1].LyricApprovalRequired {
		t.Fatalf("users = %+v, %v", users, err)
	}
	if err := st.SetUserLyricApproval(ctx, "missing", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing user approval = %v", err)
	}
	if err := st.ProvisionUser(ctx, "charlie", ""); err != nil {
		t.Fatal(err)
	}
	charlie, err := st.UserByUsername(ctx, "charlie")
	if err != nil || !charlie.LyricApprovalRequired {
		t.Fatalf("provisioned user = %+v, %v", charlie, err)
	}
	ext, err := st.UpsertExternalUser(ctx, "issuer", "sub", "external", "External", "", false)
	if err != nil || !ext.LyricApprovalRequired {
		t.Fatalf("external user = %+v, %v", ext, err)
	}
}

func TestLyricTaskIssueLifecycleHelpers(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "u1", "alice")
	testTrack(t, st, lib, "t1", "Lifecycle")
	if _, err := st.RequestHighPrecisionLyric(ctx, "u1", "t1", ""); err != nil {
		t.Fatal(err)
	}
	tasks, err := st.ListLyricTasks(ctx, LyricTaskWaitingApproval, 10)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("waiting tasks = %+v, %v", tasks, err)
	}
	taskID := tasks[0].ID
	if err := st.ApproveLyricTask(ctx, taskID); err != nil {
		t.Fatal(err)
	}
	task, err := st.LyricGenerationTask(ctx, taskID)
	if err != nil || task.Status != LyricTaskQueued || task.RequesterCount != 1 || task.Requesters != "alice" {
		t.Fatalf("approved task = %+v, %v", task, err)
	}
	if err := st.RejectLyricTask(ctx, taskID); err != nil {
		t.Fatal(err)
	}
	task, _ = st.LyricGenerationTask(ctx, taskID)
	if task.Status != LyricTaskCancelled || task.FinishedAt == "" {
		t.Fatalf("cancelled task = %+v", task)
	}
	if err := st.ApproveLyricTask(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approve missing = %v", err)
	}

	if err := st.SaveLyric(ctx, Lyric{
		TrackID: "t1", Origin: LyricOriginGenerated, Source: "generated",
		Content: "[00:01.00]gen\n", TranslationState: "none",
	}); err != nil {
		t.Fatal(err)
	}
	l, _ := st.Lyric(ctx, "t1")
	out, err := st.RequestHighPrecisionLyric(ctx, "u1", "t1", l.Version)
	if err != nil || out.IssueID == "" {
		t.Fatalf("issue request = %+v, %v", out, err)
	}
	if err := st.ResolveLyricIssue(ctx, out.IssueID, "open"); err == nil {
		t.Fatal("invalid issue status accepted")
	}
	if err := st.ResolveLyricIssue(ctx, out.IssueID, LyricIssueDismissed); err != nil {
		t.Fatal(err)
	}
	if err := st.ResolveLyricIssue(ctx, "missing", LyricIssueResolved); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolve missing issue = %v", err)
	}
	issues, err := st.ListLyricIssues(ctx, LyricIssueDismissed, 10)
	if err != nil || len(issues) != 1 || issues[0].ReportCount != 1 || issues[0].Reporters != "alice" {
		t.Fatalf("dismissed issues = %+v, %v", issues, err)
	}
}

func TestDeleteLyricTaskRules(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	lib := seedLibrary(t, st)
	seedUser(t, st, "admin", "admin")
	if err := st.SetUserAdmin(ctx, "admin", true); err != nil {
		t.Fatal(err)
	}
	testTrack(t, st, lib, "t1", "Delete Me")
	testTrack(t, st, lib, "t2", "Processing")

	// Queued task can be deleted and its linked request rows go with it.
	queued, err := st.AdminQueueHighPrecision(ctx, "admin", "t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteLyricTask(ctx, queued.TaskID); err != nil {
		t.Fatalf("delete queued: %v", err)
	}
	if _, err := st.LyricGenerationTask(ctx, queued.TaskID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted task lookup err = %v", err)
	}
	var reqCount int
	if err := st.DB().QueryRow(`select count(*) from lyric_generation_request where task_id = ?`, queued.TaskID).Scan(&reqCount); err != nil || reqCount != 0 {
		t.Fatalf("linked requests = %d, %v", reqCount, err)
	}

	// Processing task cannot be deleted.
	processing, err := st.AdminQueueHighPrecision(ctx, "admin", "t2")
	if err != nil {
		t.Fatal(err)
	}
	claimed, _, err := st.ClaimNextLyricTask(ctx, time.Minute)
	if err != nil || claimed == nil || claimed.ID != processing.TaskID {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	if err := st.DeleteLyricTask(ctx, claimed.ID); !errors.Is(err, ErrLyricTaskProcessing) {
		t.Fatalf("delete processing err = %v", err)
	}

	// After finishing, the task can be deleted; generated lyric remains.
	if ok, err := st.FinishLyricGenerationTask(ctx, claimed.ID, Lyric{Content: "[00:01.00]generated\n"}); err != nil || !ok {
		t.Fatalf("finish = %v, %v", ok, err)
	}
	if err := st.DeleteLyricTask(ctx, claimed.ID); err != nil {
		t.Fatalf("delete completed: %v", err)
	}
	l, err := st.Lyric(ctx, "t2")
	if err != nil || l == nil || l.Content != "[00:01.00]generated\n" {
		t.Fatalf("lyric after task delete = %+v, %v", l, err)
	}
	if err := st.DeleteLyricTask(ctx, claimed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v", err)
	}
}
