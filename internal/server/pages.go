package server

import (
	"html/template"
	"time"

	"cotests/internal/db"
)

type PublicContestCard struct {
	Contest db.Contest
	Status  string
}

type PublicSeriesView struct {
	Series     db.Series
	Status     string
	CanRead    bool
	NeedLogin  bool
	AccessHint string
	Tasks      []db.SeriesTaskSummary
}

type SampleView struct {
	Position         int
	InputArtifactID  uint
	OutputArtifactID uint
	InputText        string
	OutputText       string
	InputTruncated   bool
	OutputTruncated  bool
}

type ParticipantProblemView struct {
	AssignmentID    uint
	SeriesID        uint
	SeriesTitle     string
	SeriesStatus    string
	RevisionID      uint
	Title           string
	Code            string
	Statement       string
	PDFArtifactID   *uint
	TimeLimitMillis *int64
	MemoryLimitKiB  *int64
	Languages       []string
	Samples         []SampleView
	CanSubmit       bool
	SubmitHint      string
	AccessDenied    bool
	NeedLogin       bool
	AccessMessage   string
	ReleasedAt      *time.Time
}

type PageData struct {
	Title         string
	User          *db.User
	Error         string
	Mode          string
	Action        string
	Template      string
	Content       template.HTML
	CSRFToken     string
	Contest       *db.Contest
	ContestStatus string
	ContestCards  []PublicContestCard
	Contests      []db.Contest
	Series        []db.Series
	PublicSeries  []PublicSeriesView
	ProblemView   *ParticipantProblemView
	Problems      []db.Problem
	Problem       *db.Problem
	Revision      *db.ProblemRevision
	Revisions     []db.ProblemRevision
	Tests         []db.TestCase
}
