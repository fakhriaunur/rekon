package investigation

import (
	"testing"
	"time"

	"github.com/fakhriaunur/rekon/internal/money"
	"github.com/fakhriaunur/rekon/internal/recon"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testStore implements Store for testing.
type testStore struct {
	cases    map[string]*Case
	bySeed   map[string]*Case
	comments map[string][]Comment
}

func newTestStore() *testStore {
	return &testStore{
		cases:    make(map[string]*Case),
		bySeed:   make(map[string]*Case),
		comments: make(map[string][]Comment),
	}
}

func (s *testStore) CreateCase(c Case) error {
	s.cases[c.ID] = &c
	seedKey := c.RunID + "|" + c.SeedID
	s.bySeed[seedKey] = &c
	return nil
}

func (s *testStore) GetCase(id string) (*Case, bool) {
	c, ok := s.cases[id]
	if !ok {
		return nil, false
	}
	cp := *c
	return &cp, true
}

func (s *testStore) GetCaseBySeed(runID, seedID string) (*Case, bool) {
	seedKey := runID + "|" + seedID
	c, ok := s.bySeed[seedKey]
	if !ok {
		return nil, false
	}
	cp := *c
	return &cp, true
}

func (s *testStore) ListCasesByRun(runID string) ([]Case, error) {
	var result []Case
	for _, c := range s.cases {
		if c.RunID == runID {
			result = append(result, *c)
		}
	}
	return result, nil
}

func (s *testStore) ListUnresolvedCasesByRun(runID string) ([]Case, error) {
	var result []Case
	for _, c := range s.cases {
		if c.RunID == runID && (c.Status == StatusOpen || c.Status == StatusUnderReview) {
			result = append(result, *c)
		}
	}
	return result, nil
}

func (s *testStore) UpdateCase(c Case) error {
	existing, ok := s.cases[c.ID]
	if !ok {
		return nil
	}
	*existing = c
	seedKey := c.RunID + "|" + c.SeedID
	s.bySeed[seedKey] = existing
	return nil
}

func (s *testStore) AddComment(comment Comment) error {
	s.comments[comment.BreakID] = append(s.comments[comment.BreakID], comment)
	return nil
}

func (s *testStore) ListComments(breakID string) ([]Comment, error) {
	comments := s.comments[breakID]
	result := make([]Comment, len(comments))
	copy(result, comments)
	return result, nil
}

func TestStatusString(t *testing.T) {
	assert.Equal(t, "open", StatusOpen.String())
	assert.Equal(t, "under review", StatusUnderReview.String())
	assert.Equal(t, "resolved", StatusResolved.String())
	assert.Equal(t, "closed", StatusClosed.String())
}

func TestStatusDBString(t *testing.T) {
	assert.Equal(t, "open", StatusOpen.DBString())
	assert.Equal(t, "under_review", StatusUnderReview.DBString())
	assert.Equal(t, "resolved", StatusResolved.DBString())
	assert.Equal(t, "closed", StatusClosed.DBString())
}

func TestParseStatus(t *testing.T) {
	tests := []struct {
		input string
		want  Status
		err   bool
	}{
		{"open", StatusOpen, false},
		{"Open", StatusOpen, false},
		{"under_review", StatusUnderReview, false},
		{"under review", StatusUnderReview, false},
		{"Under Review", StatusUnderReview, false},
		{"resolved", StatusResolved, false},
		{"closed", StatusClosed, false},
		{"invalid", StatusOpen, true},
		{"", StatusOpen, true},
	}

	for _, tt := range tests {
		got, err := ParseStatus(tt.input)
		if tt.err {
			assert.Error(t, err, "input=%q", tt.input)
		} else {
			assert.NoError(t, err, "input=%q", tt.input)
			assert.Equal(t, tt.want, got, "input=%q", tt.input)
		}
	}
}

func TestStatusValidTransitions(t *testing.T) {
	// Open -> UnderReview, Resolved, Closed
	trans := StatusOpen.ValidTransitions()
	assert.ElementsMatch(t, []Status{StatusUnderReview, StatusResolved, StatusClosed}, trans)

	// UnderReview -> Resolved, Open, Closed
	trans = StatusUnderReview.ValidTransitions()
	assert.ElementsMatch(t, []Status{StatusResolved, StatusOpen, StatusClosed}, trans)

	// Resolved -> Closed, Open
	trans = StatusResolved.ValidTransitions()
	assert.ElementsMatch(t, []Status{StatusClosed, StatusOpen}, trans)

	// Closed -> Open only
	trans = StatusClosed.ValidTransitions()
	assert.ElementsMatch(t, []Status{StatusOpen}, trans)
}

func TestCanTransitionTo(t *testing.T) {
	assert.True(t, StatusOpen.CanTransitionTo(StatusUnderReview))
	assert.True(t, StatusOpen.CanTransitionTo(StatusResolved))
	assert.True(t, StatusOpen.CanTransitionTo(StatusClosed))
	assert.False(t, StatusOpen.CanTransitionTo(StatusOpen)) // no self-transition

	assert.False(t, StatusClosed.CanTransitionTo(StatusResolved))
	assert.False(t, StatusClosed.CanTransitionTo(StatusUnderReview))
	assert.True(t, StatusClosed.CanTransitionTo(StatusOpen))
}

func TestNewCaseFromSeed(t *testing.T) {
	amt := money.NewAmountFromInt64(100000, "IDR")

	seed := recon.BreakSeed{
		Type: recon.BreakOrphanExternal,
		ExternalRecord: &recon.Record{
			Identity:   recon.RecordIdentity{RunID: "run-1", Sequence: 0},
			Reference:  "EXT-001",
			Amount:     amt,
			SourceRole: recon.SourceExternal,
		},
		Reason: "no matching internal record",
	}

	c := NewCaseFromSeed("case-1", "run-1", seed)
	assert.Equal(t, "case-1", c.ID)
	assert.Equal(t, "run-1", c.RunID)
	assert.Equal(t, "ext-0", c.SeedID)
	assert.Equal(t, "orphan external", c.Type)
	assert.Equal(t, StatusOpen, c.Status)
	assert.Equal(t, "EXT-001", c.ExternalRef)
	assert.Equal(t, "100000.00 IDR", c.ExternalAmt)
	assert.Empty(t, c.InternalRef)
	assert.Empty(t, c.InternalAmt)
	assert.Equal(t, "no matching internal record", c.Reason)
}

func TestNewCaseFromSeed_OrphanInternal(t *testing.T) {
	amt := money.NewAmountFromInt64(200000, "IDR")
	seed := recon.BreakSeed{
		Type: recon.BreakOrphanInternal,
		InternalRecord: &recon.Record{
			Identity:   recon.RecordIdentity{RunID: "run-1", Sequence: 3},
			Reference:  "INT-001",
			Amount:     amt,
			SourceRole: recon.SourceInternal,
		},
		Reason: "no matching external record",
	}

	c := NewCaseFromSeed("case-2", "run-1", seed)
	assert.Equal(t, "int-3", c.SeedID)
	assert.Equal(t, "orphan internal", c.Type)
	assert.Empty(t, c.ExternalRef)
	assert.Equal(t, "INT-001", c.InternalRef)
	assert.Equal(t, "200000.00 IDR", c.InternalAmt)
}

func TestNewCaseFromSeed_AmountMismatch(t *testing.T) {
	extAmt := money.NewAmountFromInt64(100000, "IDR")
	intAmt := money.NewAmountFromInt64(95000, "IDR")
	seed := recon.BreakSeed{
		Type: recon.BreakAmountMismatch,
		ExternalRecord: &recon.Record{
			Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
			Reference: "EXT-001",
			Amount:    extAmt,
		},
		InternalRecord: &recon.Record{
			Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 1},
			Reference: "INT-001",
			Amount:    intAmt,
		},
		Reason: "amounts differ",
	}

	c := NewCaseFromSeed("case-3", "run-1", seed)
	assert.Equal(t, "mismatch-0-1", c.SeedID)
	assert.Equal(t, "amount mismatch", c.Type)
	assert.Equal(t, "EXT-001", c.ExternalRef)
	assert.Equal(t, "INT-001", c.InternalRef)
	assert.Equal(t, "100000.00 IDR", c.ExternalAmt)
	assert.Equal(t, "95000.00 IDR", c.InternalAmt)
}

func TestBreakTypeShortType(t *testing.T) {
	assert.Equal(t, "orphan_external", recon.BreakOrphanExternal.ShortType())
	assert.Equal(t, "orphan_internal", recon.BreakOrphanInternal.ShortType())
	assert.Equal(t, "amount_mismatch", recon.BreakAmountMismatch.ShortType())
}

func TestMaterializeBreaks(t *testing.T) {
	store := newTestStore()
	svc := NewService(store)

	amt := money.NewAmountFromInt64(100000, "IDR")
	seeds := []recon.BreakSeed{
		{
			Type: recon.BreakOrphanExternal,
			ExternalRecord: &recon.Record{
				Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
				Reference: "EXT-001",
				Amount:    amt,
			},
			Reason: "no matching internal",
		},
		{
			Type: recon.BreakOrphanInternal,
			InternalRecord: &recon.Record{
				Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 1},
				Reference: "INT-001",
				Amount:    amt,
			},
			Reason: "no matching external",
		},
	}

	created, err := svc.MaterializeBreaks("run-1", seeds)
	require.NoError(t, err)
	assert.Equal(t, 2, len(created))

	// Check cases are in store.
	for _, c := range created {
		got, ok := store.GetCase(c.ID)
		require.True(t, ok)
		assert.Equal(t, c.ID, got.ID)
		assert.Equal(t, "run-1", got.RunID)
	}

	// Idempotent: calling again should not create duplicates.
	created2, err := svc.MaterializeBreaks("run-1", seeds)
	require.NoError(t, err)
	assert.Equal(t, 0, len(created2), "should skip existing seeds")
}

func TestAssignOwner(t *testing.T) {
	store := newTestStore()
	svc := NewService(store)

	// Create a case.
	amt := money.NewAmountFromInt64(100000, "IDR")
	seed := recon.BreakSeed{
		Type: recon.BreakOrphanExternal,
		ExternalRecord: &recon.Record{
			Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
			Reference: "EXT-001",
			Amount:    amt,
		},
		Reason: "test",
	}
	created, _ := svc.MaterializeBreaks("run-1", []recon.BreakSeed{seed})
	require.Equal(t, 1, len(created))

	// Assign owner.
	updated, err := svc.AssignOwner(created[0].ID, "Alice")
	require.NoError(t, err)
	assert.Equal(t, "Alice", updated.Owner)

	// Verify persistence.
	got, _ := svc.GetCase(created[0].ID)
	assert.Equal(t, "Alice", got.Owner)

	// Reassign to different owner.
	updated2, err := svc.AssignOwner(created[0].ID, "Bob")
	require.NoError(t, err)
	assert.Equal(t, "Bob", updated2.Owner)
}

func TestChangeStatus_Valid(t *testing.T) {
	store := newTestStore()
	svc := NewService(store)

	amt := money.NewAmountFromInt64(100000, "IDR")
	seed := recon.BreakSeed{
		Type: recon.BreakOrphanExternal,
		ExternalRecord: &recon.Record{
			Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
			Reference: "EXT-001",
			Amount:    amt,
		},
		Reason: "test",
	}
	created, _ := svc.MaterializeBreaks("run-1", []recon.BreakSeed{seed})

	// Open -> UnderReview
	updated, err := svc.ChangeStatus(created[0].ID, StatusUnderReview)
	require.NoError(t, err)
	assert.Equal(t, StatusUnderReview, updated.Status)

	// UnderReview -> Resolved
	updated, err = svc.ChangeStatus(created[0].ID, StatusResolved)
	require.NoError(t, err)
	assert.Equal(t, StatusResolved, updated.Status)

	// Resolved -> Closed
	updated, err = svc.ChangeStatus(created[0].ID, StatusClosed)
	require.NoError(t, err)
	assert.Equal(t, StatusClosed, updated.Status)

	// Closed -> Open (reopen)
	updated, err = svc.ChangeStatus(created[0].ID, StatusOpen)
	require.NoError(t, err)
	assert.Equal(t, StatusOpen, updated.Status)
}

func TestChangeStatus_Invalid(t *testing.T) {
	store := newTestStore()
	svc := NewService(store)

	amt := money.NewAmountFromInt64(100000, "IDR")
	seed := recon.BreakSeed{
		Type: recon.BreakOrphanExternal,
		ExternalRecord: &recon.Record{
			Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
			Reference: "EXT-001",
			Amount:    amt,
		},
		Reason: "test",
	}
	created, _ := svc.MaterializeBreaks("run-1", []recon.BreakSeed{seed})

	// Open -> Open (self-transition) should fail.
	_, err := svc.ChangeStatus(created[0].ID, StatusOpen)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cannot transition")

	// Open -> UnderReview (valid).
	_, err = svc.ChangeStatus(created[0].ID, StatusUnderReview)
	require.NoError(t, err)

	// UnderReview -> UnderReview (self-transition) is NOT valid.
	_, err = svc.ChangeStatus(created[0].ID, StatusUnderReview)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cannot transition")
}

func TestAddComment(t *testing.T) {
	store := newTestStore()
	svc := NewService(store)

	amt := money.NewAmountFromInt64(100000, "IDR")
	seed := recon.BreakSeed{
		Type: recon.BreakOrphanExternal,
		ExternalRecord: &recon.Record{
			Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
			Reference: "EXT-001",
			Amount:    amt,
		},
		Reason: "test",
	}
	created, _ := svc.MaterializeBreaks("run-1", []recon.BreakSeed{seed})
	caseID := created[0].ID

	// Add a comment.
	comment, err := svc.AddComment(caseID, "Alice", "This looks like a data entry error")
	require.NoError(t, err)
	assert.Equal(t, caseID, comment.BreakID)
	assert.Equal(t, "Alice", comment.Author)
	assert.Equal(t, "This looks like a data entry error", comment.Message)

	// Add another comment.
	comment2, err := svc.AddComment(caseID, "Bob", "Verified, need to update the record")
	require.NoError(t, err)
	assert.Equal(t, "Bob", comment2.Author)

	// List comments.
	comments, err := svc.GetComments(caseID)
	require.NoError(t, err)
	assert.Equal(t, 2, len(comments))
	assert.Equal(t, "Alice", comments[0].Author)
	assert.Equal(t, "Bob", comments[1].Author)
}

func TestAddCommentToNonexistentCase(t *testing.T) {
	store := newTestStore()
	svc := NewService(store)

	_, err := svc.AddComment("nonexistent", "Alice", "test")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestAddCommentUpdatesCaseUpdatedAt(t *testing.T) {
	// Verifies that adding a comment updates the case's UpdatedAt timestamp,
	// fixing the scrutiny regression where #updated-at-display stayed stale
	// after comment actions.
	store := newTestStore()
	svc := NewService(store)

	amt := money.NewAmountFromInt64(100000, "IDR")
	seed := recon.BreakSeed{
		Type: recon.BreakOrphanExternal,
		ExternalRecord: &recon.Record{
			Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
			Reference: "EXT-001",
			Amount:    amt,
		},
		Reason: "test",
	}
	created, _ := svc.MaterializeBreaks("run-1", []recon.BreakSeed{seed})
	require.Equal(t, 1, len(created))
	caseID := created[0].ID

	// Record the case's initial UpdatedAt.
	initialCase, err := svc.GetCase(caseID)
	require.NoError(t, err)
	initialUpdatedAt := initialCase.UpdatedAt

	// Brief sleep so timestamps differ.
	time.Sleep(1 * time.Millisecond)

	// Add a comment.
	_, err = svc.AddComment(caseID, "Alice", "Investigating")
	require.NoError(t, err)

	// Verify case UpdatedAt moved forward.
	updatedCase, err := svc.GetCase(caseID)
	require.NoError(t, err)
	assert.True(t, updatedCase.UpdatedAt.After(initialUpdatedAt),
		"case UpdatedAt should advance after adding a comment")
}

func TestListUnresolvedCases(t *testing.T) {
	store := newTestStore()
	svc := NewService(store)

	// Create cases with different statuses.
	amt := money.NewAmountFromInt64(100000, "IDR")
	seeds := []recon.BreakSeed{
		{
			Type: recon.BreakOrphanExternal,
			ExternalRecord: &recon.Record{
				Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 0},
				Reference: "EXT-001",
				Amount:    amt,
			},
			Reason: "test1",
		},
		{
			Type: recon.BreakOrphanExternal,
			ExternalRecord: &recon.Record{
				Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 1},
				Reference: "EXT-002",
				Amount:    amt,
			},
			Reason: "test2",
		},
		{
			Type: recon.BreakOrphanExternal,
			ExternalRecord: &recon.Record{
				Identity:  recon.RecordIdentity{RunID: "run-1", Sequence: 2},
				Reference: "EXT-003",
				Amount:    amt,
			},
			Reason: "test3",
		},
	}
	created, _ := svc.MaterializeBreaks("run-1", seeds)
	require.Equal(t, 3, len(created))

	// Resolve one.
	_, err := svc.ChangeStatus(created[0].ID, StatusResolved)
	require.NoError(t, err)

	// Close another.
	_, err = svc.ChangeStatus(created[1].ID, StatusClosed)
	require.NoError(t, err)

	// Only the third should remain unresolved.
	unresolved, err := svc.ListUnresolvedCasesByRun("run-1")
	require.NoError(t, err)
	assert.Equal(t, 1, len(unresolved))
	assert.Equal(t, created[2].ID, unresolved[0].ID)
	assert.Equal(t, StatusOpen, unresolved[0].Status)
}

func TestNewCaseFromSeed_ExternalRefFallback(t *testing.T) {
	// Test that externalRef and internalRef methods on BreakSeed work.
	seed := recon.BreakSeed{
		Type:           recon.BreakOrphanExternal,
		ExternalRecord: &recon.Record{Reference: "EXT-001"},
		Reason:         "test",
	}
	assert.Equal(t, "EXT-001", seed.ExternalRecord.Reference)
	assert.Nil(t, seed.InternalRecord)
}
