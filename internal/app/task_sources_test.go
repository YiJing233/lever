package app

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"lever/internal/model"
	"lever/internal/plugin"
	"lever/internal/plugin/builtin"
	"lever/internal/store"
)

func TestLarkTaskSourceStoresExplicitScopeAcrossRestart(t *testing.T) {
	const (
		current = "00000000-0000-4000-8000-000000000001"
		daily   = "00000000-0000-4000-8000-000000000002"
		old     = "00000000000040008000000000000003"
		older   = "00000000000040008000000000000004"
	)
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{Store: db, taskAdapters: builtin.TaskSourceAdapters()}
	t.Cleanup(func() { a.Store.Close() })
	ctx := t.Context()
	if err := a.initPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	create := model.TaskSourceCreate{PluginID: "lever.lark-todos", ContributionID: "lark-todos", Target: "account"}
	if _, err := a.AddTaskSource(ctx, create); err == nil {
		t.Fatal("created a source without choosing groups")
	}
	create.LarkScope = &model.LarkTaskScope{SectionIDs: []string{current}}
	if _, err := a.AddTaskSource(ctx, create); err == nil {
		t.Fatal("missing item selection implicitly accepted every existing task")
	}
	create.Target = ""
	create.LarkScope.ExcludedTaskIDs = []string{}
	if _, err := a.AddTaskSource(ctx, create); err == nil {
		t.Fatal("created a subscription without the previewed account")
	}
	if _, err := db.DB.Exec(`INSERT INTO task_sources(id,plugin_id,contribution_id,target_id,name)
VALUES('legacy','lever.lark-todos','lark-todos','account','Tasks')`); err != nil {
		t.Fatal(err)
	}
	source, err := taskSource(ctx, db.DB, "legacy")
	if err != nil || source.LarkScope == nil || !source.LarkScope.AllAssigned ||
		len(source.LarkScope.SectionIDs) != 0 || source.LarkScope.Filters != nil {
		t.Fatalf("legacy all-groups scope changed: %+v, %v", source, err)
	}
	if err := a.UpdateTaskSource(ctx, "legacy", model.TaskSourceUpdate{LarkScope: &model.LarkTaskScope{}}); err == nil {
		t.Fatal("an empty edit silently subscribed to all groups")
	}
	if err := a.UpdateTaskSource(ctx, "legacy", model.TaskSourceUpdate{LarkScope: &model.LarkTaskScope{
		SectionIDs: []string{daily, current}, ExcludedTaskIDs: []string{older, old, older},
		Filters: &model.LarkTaskFilters{
			DueWindow:     model.LarkTaskDueWindowWeek,
			TitleIncludes: []string{" Report ", "report", "计划"},
			TitleExcludes: []string{"Draft"},
			SkipRecurring: true,
		},
	}}); err != nil {
		t.Fatal(err)
	}
	paused := false
	if err := a.UpdateTaskSource(ctx, "legacy", model.TaskSourceUpdate{Enabled: &paused}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a.Store = reopened
	source, err = taskSource(ctx, reopened.DB, "legacy")
	if err != nil || source.Enabled || source.LarkScope == nil || source.LarkScope.AllAssigned ||
		!slices.Equal(source.LarkScope.SectionIDs, []string{current, daily}) ||
		!slices.Equal(source.LarkScope.ExcludedTaskIDs, []string{old, older}) {
		t.Fatalf("scope did not survive pause and restart: %+v, %v", source.LarkScope, err)
	}
	filters := source.LarkScope.Filters
	if filters == nil || filters.DueWindow != model.LarkTaskDueWindowWeek || !filters.SkipRecurring ||
		!slices.Equal(filters.TitleIncludes, []string{"Report", "计划"}) || !slices.Equal(filters.TitleExcludes, []string{"Draft"}) {
		t.Fatalf("filters did not survive restart: %+v", filters)
	}
	blank, custom := " ", "  Work todos "
	if err := a.UpdateTaskSource(ctx, "legacy", model.TaskSourceUpdate{Name: &blank}); err == nil {
		t.Fatal("renamed a source to an empty name")
	}
	if err := a.UpdateTaskSource(ctx, "legacy", model.TaskSourceUpdate{Name: &custom}); err != nil {
		t.Fatal(err)
	}
	if err := a.saveTaskSync(ctx, "legacy", plugin.TaskSourceBatch{VisibleIDs: []string{}}, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	source, err = taskSource(ctx, reopened.DB, "legacy")
	if err != nil || source.Name != "Work todos" || source.Enabled {
		t.Fatalf("rename was not kept across a pull or changed sync state: %+v, %v", source, err)
	}
	all := model.LarkTaskScope{AllAssigned: true, SectionIDs: []string{}, ExcludedTaskIDs: []string{old}}
	if err := a.UpdateTaskSource(ctx, "legacy", model.TaskSourceUpdate{LarkScope: &all}); err != nil {
		t.Fatal(err)
	}
	source, err = taskSource(ctx, reopened.DB, "legacy")
	if err != nil || source.LarkScope == nil || !source.LarkScope.AllAssigned ||
		!slices.Equal(source.LarkScope.ExcludedTaskIDs, []string{old}) || source.LarkScope.Filters != nil {
		t.Fatalf("explicit all-assigned scope did not replace the previous rules: %+v, %v", source.LarkScope, err)
	}
}

func TestTaskSourceVisibilityReconcilesCachedRowsAfterSuccessfulPull(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{Store: db}
	ctx := t.Context()
	if err := a.initPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	// A source saved before group filters has no selection or per-item visibility.
	if _, err := db.DB.Exec(`INSERT INTO task_sources(id,plugin_id,contribution_id,target_id,name)
VALUES('source','lever.lark-todos','lark-todos','account','Tasks')`); err != nil {
		t.Fatal(err)
	}
	items := []plugin.TaskSourceItem{}
	for _, id := range []string{"daily", "old", "local"} {
		items = append(items, plugin.TaskSourceItem{TaskSourceRef: plugin.TaskSourceRef{ExternalID: id},
			Kind: "todo", State: "open", Title: id})
	}
	save := func(visible []string, failure string) {
		t.Helper()
		err := a.saveTaskSync(ctx, "source", plugin.TaskSourceBatch{Name: "Tasks", Items: items, VisibleIDs: visible}, failure, time.Now())
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func() []model.ExternalTask {
		t.Helper()
		rows, err := a.ExternalTasks(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	save(nil, "")
	all := read()
	if len(all) != 3 || all[0].Title != "local" {
		t.Fatalf("unexpected initial tasks: %+v", all)
	}
	if err := a.SetExternalTaskDone(ctx, all[0].ID, true); err != nil {
		t.Fatal(err)
	}
	all[0].Done = true
	items = nil // Already cached items can enter or leave the visible set.
	save([]string{"daily"}, "")
	if got := read(); !reflect.DeepEqual(got, []model.ExternalTask{all[0], all[2]}) {
		t.Fatalf("narrowing lost local work or kept an unselected task: %+v", got)
	}
	save([]string{}, "response")
	if got := read(); len(got) != 2 {
		t.Fatalf("failed pull changed the visible snapshot: %+v", got)
	}
	save([]string{}, "")
	if got := read(); !reflect.DeepEqual(got, all[:1]) {
		t.Fatalf("empty selection failed to retire old tasks: %+v", got)
	}
	save([]string{"old", "local", "daily"}, "")
	if got := read(); !reflect.DeepEqual(got, all) {
		t.Fatalf("restoring groups changed local IDs or completion: %+v", got)
	}
}

type fakeTaskSourceAdapter struct {
	pull func(context.Context, plugin.TaskSourceTarget, string, []plugin.TaskSourceRef) (plugin.TaskSourceBatch, error)
}

func (f fakeTaskSourceAdapter) Resolve(context.Context, string) (plugin.TaskSourceTarget, error) {
	return plugin.TaskSourceTarget{ID: "target", Name: "Tasks"}, nil
}

func (f fakeTaskSourceAdapter) Pull(ctx context.Context, target plugin.TaskSourceTarget, cursor string, open []plugin.TaskSourceRef) (plugin.TaskSourceBatch, error) {
	return f.pull(ctx, target, cursor, open)
}

func TestTaskSourceSyncFreezesFinalizedItemsAndResumesOnReactivation(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	var nextBatch plugin.TaskSourceBatch
	var pulledOpen []string
	adapter := fakeTaskSourceAdapter{
		pull: func(_ context.Context, _ plugin.TaskSourceTarget, _ string, open []plugin.TaskSourceRef) (plugin.TaskSourceBatch, error) {
			pulledOpen = make([]string, 0, len(open))
			for _, ref := range open {
				pulledOpen = append(pulledOpen, ref.ExternalID)
			}
			slices.Sort(pulledOpen)
			return nextBatch, nil
		},
	}
	a := &App{
		ctx:   ctx,
		Store: db,
		taskAdapters: map[[2]string]plugin.TaskSourceAdapter{
			{"lever.lark-todos", "lark-todos"}: adapter,
		},
	}
	if err := a.initPlugins(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO task_sources(id,plugin_id,contribution_id,target_id,name)
VALUES('source','lever.lark-todos','lark-todos','account','Tasks')`); err != nil {
		t.Fatal(err)
	}
	syncNow := func(batch plugin.TaskSourceBatch) {
		t.Helper()
		nextBatch = batch
		if _, err := db.DB.Exec(`UPDATE task_sources SET next_sync_at=0 WHERE id='source'`); err != nil {
			t.Fatal(err)
		}
		if err := a.syncTaskSource(taskSubscription{TaskSource: model.TaskSource{ID: "source"}}); err != nil {
			t.Fatal(err)
		}
	}
	item := func(extID, state, title string, meta ...string) plugin.TaskSourceItem {
		return plugin.TaskSourceItem{
			TaskSourceRef: plugin.TaskSourceRef{ExternalID: extID, Reference: "#" + extID},
			Kind:          "todo",
			State:         state,
			Title:         title,
			Meta:          meta,
		}
	}
	extEventsSince := func(seq int64) int {
		t.Helper()
		var count int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM events WHERE sequence>? AND json_extract(data,'$.type')='external-tasks'`, seq).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	lastEventSeq := func() int64 {
		t.Helper()
		var seq int64
		if err := db.DB.QueryRow(`SELECT COALESCE(MAX(sequence),0) FROM events`).Scan(&seq); err != nil {
			t.Fatal(err)
		}
		return seq
	}

	keys := []string{"active", "done", "archived", "deleted", "done-archived"}
	initial := make([]plugin.TaskSourceItem, 0, len(keys))
	for _, k := range keys {
		initial = append(initial, item(k, "open", k))
	}
	syncNow(plugin.TaskSourceBatch{Items: initial, VisibleIDs: keys})

	rows, err := a.ExternalTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byTitle := map[string]model.ExternalTask{}
	for _, row := range rows {
		byTitle[row.Title] = row
	}
	if len(byTitle) != len(keys) {
		t.Fatalf("unexpected initial tasks: %+v", rows)
	}

	loc := model.TaskLocation{Record: model.TaskRecordExternal}
	if err := a.SetExternalTaskDone(ctx, byTitle["done"].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := a.UpdateTaskWorkflow(ctx, byTitle["archived"].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "close"}); err != nil {
		t.Fatal(err)
	}
	if err := a.UpdateTaskWorkflow(ctx, byTitle["deleted"].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "delete"}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetExternalTaskDone(ctx, byTitle["done-archived"].ID, true); err != nil {
		t.Fatal(err)
	}
	if err := a.UpdateTaskWorkflow(ctx, byTitle["done-archived"].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "close"}); err != nil {
		t.Fatal(err)
	}

	// Deleted external tasks leave list queries and @-mention suggestions while remaining readable by ID.
	visible, err := a.ExternalTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 4 || slices.ContainsFunc(visible, func(task model.ExternalTask) bool { return task.ID == byTitle["deleted"].ID }) {
		t.Fatalf("deleted external task leaked into ExternalTasks: %+v", visible)
	}
	refs, err := a.BoardReferences(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(refs, func(ref model.Reference) bool { return ref.ID == byTitle["deleted"].ID }) {
		t.Fatalf("deleted external task leaked into BoardReferences: %+v", refs)
	}

	// Sync must omit finalized items from open tracking and skip updating their data/in_scope.
	seq := lastEventSeq()
	syncNow(plugin.TaskSourceBatch{
		Items: []plugin.TaskSourceItem{
			item("active", "open", "active"),
			item("done", "completed", "done changed", "updated"),
			item("archived", "closed", "archived changed", "updated"),
			item("deleted", "closed", "deleted changed", "updated"),
			item("done-archived", "completed", "done-archived changed"),
		},
		VisibleIDs: []string{"active"},
	})
	if !slices.Equal(pulledOpen, []string{"active"}) {
		t.Fatalf("finalized items were still passed in open refs: %v", pulledOpen)
	}
	if got := extEventsSince(seq); got != 0 {
		t.Fatalf("frozen items emitted %d external-tasks events", got)
	}
	for _, k := range []string{"done", "archived", "deleted", "done-archived"} {
		got, err := a.ExternalTask(ctx, byTitle[k].ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Title != k || got.State != "open" || len(got.Meta) != 0 {
			t.Fatalf("finalized item %q was mutated by sync: %+v", k, got)
		}
		var inScope int
		if err := db.DB.QueryRow(`SELECT in_scope FROM issues WHERE source_kind='external' AND id=?`, got.ID).Scan(&inScope); err != nil || inScope != 1 {
			t.Fatalf("finalized item %q changed in_scope=%d, err=%v", k, inScope, err)
		}
	}
	var totalRows int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM issues WHERE source_kind='external' AND source_id='source'`).Scan(&totalRows); err != nil || totalRows != len(keys) {
		t.Fatalf("sync inserted duplicate rows for finalized items: count=%d err=%v", totalRows, err)
	}

	// Unavailable updates are also ignored for finalized items.
	seq = lastEventSeq()
	syncNow(plugin.TaskSourceBatch{
		Items: []plugin.TaskSourceItem{
			item("done", "unavailable", ""),
			item("archived", "unavailable", ""),
			item("deleted", "unavailable", ""),
		},
		VisibleIDs: []string{"active"},
	})
	if got := extEventsSince(seq); got != 0 {
		t.Fatalf("unavailable updates for frozen items emitted %d external-tasks events", got)
	}
	for _, k := range []string{"done", "archived", "deleted"} {
		got, err := a.ExternalTask(ctx, byTitle[k].ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != "open" {
			t.Fatalf("finalized item %q became %q", k, got.State)
		}
	}

	// Unarchiving a completed item keeps it frozen while done=1 still holds.
	if err := a.UpdateTaskWorkflow(ctx, byTitle["done-archived"].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "reopen"}); err != nil {
		t.Fatal(err)
	}
	seq = lastEventSeq()
	syncNow(plugin.TaskSourceBatch{
		Items:      []plugin.TaskSourceItem{item("done-archived", "completed", "still frozen")},
		VisibleIDs: []string{"active"},
	})
	if !slices.Equal(pulledOpen, []string{"active"}) || extEventsSince(seq) != 0 {
		t.Fatalf("completed item resumed syncing before uncompleting: open=%v events=%d", pulledOpen, extEventsSince(seq))
	}
	if got, err := a.ExternalTask(ctx, byTitle["done-archived"].ID); err != nil || got.Title != "done-archived" || got.State != "open" {
		t.Fatalf("completed item changed after unarchive alone: %+v, %v", got, err)
	}

	// Reactivating archived/completed items resumes open tracking and updates on the next sync.
	if err := a.UpdateTaskWorkflow(ctx, byTitle["archived"].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "reopen"}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetExternalTaskDone(ctx, byTitle["done"].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := a.UpdateTaskWorkflow(ctx, byTitle["done-archived"].ID, model.TaskWorkflowUpdate{TaskLocation: loc, Action: "todo"}); err != nil {
		t.Fatal(err)
	}
	seq = lastEventSeq()
	syncNow(plugin.TaskSourceBatch{
		Items: []plugin.TaskSourceItem{
			item("active", "open", "active"),
			item("archived", "closed", "archived synced"),
			item("done", "unavailable", ""),
			item("done-archived", "open", "done-archived synced"),
			item("deleted", "closed", "deleted must stay frozen"),
		},
		VisibleIDs: []string{"active", "done-archived"},
	})
	wantOpen := []string{"active", "archived", "done", "done-archived"}
	if !slices.Equal(pulledOpen, wantOpen) {
		t.Fatalf("reactivated items did not rejoin open refs: got %v, want %v", pulledOpen, wantOpen)
	}
	if got := extEventsSince(seq); got != 1 {
		t.Fatalf("expected external-tasks event after reactivated sync, got %d", got)
	}
	if got, err := a.ExternalTask(ctx, byTitle["archived"].ID); err != nil || got.Title != "archived synced" || got.State != "closed" {
		t.Fatalf("reopened archived item did not sync: %+v, %v", got, err)
	}
	if got, err := a.ExternalTask(ctx, byTitle["done"].ID); err != nil || got.State != "unavailable" {
		t.Fatalf("reopened done item did not receive unavailable update: %+v, %v", got, err)
	}
	if got, err := a.ExternalTask(ctx, byTitle["done-archived"].ID); err != nil || got.Title != "done-archived synced" || got.State != "open" {
		t.Fatalf("returned-to-todo item did not sync: %+v, %v", got, err)
	}
	if got, err := a.ExternalTask(ctx, byTitle["deleted"].ID); err != nil || got.Title != "deleted" || got.State != "open" {
		t.Fatalf("deleted item was mutated on later sync: %+v, %v", got, err)
	}
	visible, err = a.ExternalTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(visible, func(task model.ExternalTask) bool { return task.ID == byTitle["deleted"].ID }) {
		t.Fatalf("deleted item resurrected in ExternalTasks: %+v", visible)
	}
}
