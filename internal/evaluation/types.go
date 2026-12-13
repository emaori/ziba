// Package evaluation exercises production AI adapters and pipeline rules using
// versioned scenarios, recorded exchanges and optional live provider requests.
package evaluation

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/domain"
	"github.com/emaori/ziba/internal/pipeline"
)

type Status string

const (
	Pass         Status = "PASS"
	Fail         Status = "FAIL"
	Skip         Status = "SKIP"
	NotRun       Status = "NOT RUN"
	ReviewNeeded Status = "REVIEW"
)

type Rule struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	TestPlan    []string `json:"test_plan"`
}

type Suite struct {
	Version   int        `json:"version"`
	Name      string     `json:"name"`
	Rules     []Rule     `json:"rules"`
	Cases     []Case     `json:"cases"`
	Relations []Relation `json:"relations,omitempty"`
}

type Input struct {
	Title  string `json:"title"`
	URL    string `json:"url"`
	Author string `json:"author,omitempty"`
	Source string `json:"source,omitempty"`
	Text   string `json:"text"`
	Repeat int    `json:"repeat,omitempty"`
	Suffix string `json:"suffix,omitempty"`
}

func (i Input) Article() domain.Article {
	return domain.Article{Title: i.Title, URL: i.URL, Author: i.Author, SourceName: i.Source, FullText: i.Text}
}

type Range struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// Reply is an invented provider response used only for offline mechanics.
// Result is an assessment object or a JSON string containing summary/reply text.
type Reply struct {
	Stage        string          `json:"stage"`
	Status       int             `json:"status,omitempty"`
	Result       json.RawMessage `json:"result"`
	Stop         string          `json:"stop,omitempty"`
	InputTokens  int             `json:"input_tokens"`
	OutputTokens int             `json:"output_tokens"`
}

type Expected struct {
	Categories          *[]string             `json:"categories,omitempty"`
	Relevance           *Range                `json:"relevance,omitempty"`
	ReadingValue        *Range                `json:"reading_value,omitempty"`
	UnknownValue        *bool                 `json:"unknown_value,omitempty"`
	Quality             domain.ContentQuality `json:"quality,omitempty"`
	Eligible            *bool                 `json:"eligible,omitempty"`
	Priority            *int                  `json:"priority,omitempty"`
	Summary             *bool                 `json:"summary,omitempty"`
	AssessmentError     bool                  `json:"assessment_error,omitempty"`
	SummaryError        bool                  `json:"summary_error,omitempty"`
	AssessmentTextRunes *int                  `json:"assessment_text_runes,omitempty"`
	SummaryBody         *bool                 `json:"summary_body,omitempty"`
	Calls               *int                  `json:"calls,omitempty"`
	InputTokens         *int                  `json:"input_tokens,omitempty"`
	OutputTokens        *int                  `json:"output_tokens,omitempty"`
}

type Case struct {
	ID              string           `json:"id"`
	Description     string           `json:"description"`
	Rules           []string         `json:"rules"`
	Tags            []string         `json:"tags"`
	Split           string           `json:"split"`
	Interests       config.Interests `json:"interests"`
	Input           Input            `json:"input"`
	Script          []Reply          `json:"script"`
	Expected        Expected         `json:"expected"`
	OfflineExpected *Expected        `json:"offline_expected,omitempty"`
	Facts           []string         `json:"facts,omitempty"`
	Rubric          []string         `json:"rubric,omitempty"`
	// Protocol failures belong to offline replay, not semantic model grading.
	OfflineOnly bool `json:"offline_only,omitempty"`
}

type Relation struct {
	ID        string   `json:"id"`
	Rules     []string `json:"rules"`
	Kind      string   `json:"kind"`
	A         string   `json:"a"`
	B         string   `json:"b"`
	Tolerance int      `json:"tolerance,omitempty"`
}

type Check struct {
	Name     string `json:"name"`
	Status   Status `json:"status"`
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
}

// Exchange records bodies and usage, never credentials or request headers.
type Exchange struct {
	Stage         string          `json:"stage"`
	Request       json.RawMessage `json:"request"`
	RequestHash   string          `json:"request_hash"`
	Status        int             `json:"status"`
	Response      json.RawMessage `json:"response,omitempty"`
	ResponseText  string          `json:"response_text,omitempty"`
	Error         string          `json:"error,omitempty"`
	InputTokens   int             `json:"input_tokens"`
	OutputTokens  int             `json:"output_tokens"`
	UsageReported bool            `json:"usage_reported"`
	DurationMS    int64           `json:"duration_ms"`
}

type Output struct {
	Categories    []string               `json:"categories"`
	Relevance     *domain.RelevanceScore `json:"relevance"`
	ReadingValue  *domain.RelevanceScore `json:"reading_value"`
	Priority      *domain.RelevanceScore `json:"priority"`
	Eligible      bool                   `json:"eligible"`
	Quality       domain.ContentQuality  `json:"quality"`
	ContentReason string                 `json:"content_reason"`
	Reason        string                 `json:"reason"`
	Summary       string                 `json:"summary"`
	InputTokens   int                    `json:"input_tokens"`
	OutputTokens  int                    `json:"output_tokens"`
	Error         string                 `json:"error,omitempty"`
}

type Result struct {
	CaseID     string            `json:"case_id"`
	Provider   string            `json:"provider"`
	Trial      int               `json:"trial"`
	Status     Status            `json:"status"`
	Reason     string            `json:"reason,omitempty"`
	InputHash  string            `json:"input_hash"`
	Versions   pipeline.Versions `json:"versions"`
	Output     Output            `json:"output"`
	Checks     []Check           `json:"checks"`
	Exchanges  []Exchange        `json:"exchanges,omitempty"`
	DurationMS int64             `json:"duration_ms"`
}

type Feedback struct {
	CaseID           string `json:"case_id"`
	Provider         string `json:"provider"`
	Trial            int    `json:"trial"`
	Classification   *bool  `json:"classification"`
	Relevance        *bool  `json:"relevance"`
	ReadingValue     *bool  `json:"reading_value"`
	WorthReading     *bool  `json:"worth_reading"`
	SummarySupported *bool  `json:"summary_supported"`
	SummaryCoverage  *bool  `json:"summary_coverage"`
	SummaryClear     *bool  `json:"summary_clear"`
	Notes            string `json:"notes"`
}

type Metrics struct {
	ClassificationPrecision *float64 `json:"classification_precision"`
	ClassificationRecall    *float64 `json:"classification_recall"`
	ClassificationCases     int      `json:"classification_cases"`
	BandAgreement           *float64 `json:"band_agreement"`
	UnwantedInclusions      int      `json:"unwanted_inclusions"`
	MissedWanted            int      `json:"missed_wanted"`
	InclusionCases          int      `json:"inclusion_cases"`
	PairwiseAgreement       *float64 `json:"pairwise_agreement"`
	TopK                    int      `json:"top_k"`
	TopKValue               *float64 `json:"top_k_value_agreement"`
	HumanReviewed           int      `json:"human_reviewed"`
	TopKReviewed            int      `json:"top_k_reviewed"`
	SummarySupported        *float64 `json:"summary_supported_agreement"`
	SummaryCoverage         *float64 `json:"summary_coverage_agreement"`
	SummaryClear            *float64 `json:"summary_clarity_agreement"`
}

type Variation struct {
	CaseID           string `json:"case_id"`
	Provider         string `json:"provider"`
	Trials           int    `json:"trials"`
	RelevanceSpan    int    `json:"relevance_span"`
	ValueSpan        int    `json:"value_span"`
	CategoryVariants int    `json:"category_variants"`
}

type Difference struct {
	CaseID     string   `json:"case_id"`
	Provider   string   `json:"provider"`
	Trial      int      `json:"trial"`
	Changes    []string `json:"changes"`
	Regression bool     `json:"regression"`
	Comparable bool     `json:"comparable"`
}

type Report struct {
	Version         int                    `json:"version"`
	Started         time.Time              `json:"started"`
	Finished        time.Time              `json:"finished"`
	Mode            string                 `json:"mode"`
	Evidence        string                 `json:"evidence"`
	Selection       Selection              `json:"selection"`
	CodeVersion     string                 `json:"code_version"`
	Policy          string                 `json:"policy"`
	SuiteHash       string                 `json:"suite_hash"`
	Suite           Suite                  `json:"suite"`
	FastModel       string                 `json:"fast_model"`
	CapableModel    string                 `json:"capable_model"`
	FastEffort      config.ReasoningEffort `json:"fast_effort,omitempty"`
	CapableEffort   config.ReasoningEffort `json:"capable_effort,omitempty"`
	MaxRequests     int                    `json:"max_requests"`
	MaxTokens       int                    `json:"max_tokens"`
	MaxOutputTokens int                    `json:"max_output_tokens"`
	Requests        int                    `json:"requests"`
	InputTokens     int                    `json:"input_tokens"`
	OutputTokens    int                    `json:"output_tokens"`
	UnreportedUsage int                    `json:"unreported_usage"`
	EstimatedCost   *float64               `json:"estimated_cost,omitempty"`
	InputRate       *float64               `json:"input_rate_per_million,omitempty"`
	OutputRate      *float64               `json:"output_rate_per_million,omitempty"`
	Results         []Result               `json:"results"`
	Relations       []Check                `json:"relations"`
	Database        []Check                `json:"database"`
	RunChecks       []Check                `json:"run_checks"`
	Metrics         Metrics                `json:"metrics"`
	ProviderMetrics map[string]Metrics     `json:"provider_metrics"`
	Variation       []Variation            `json:"variation,omitempty"`
	Feedback        []Feedback             `json:"feedback,omitempty"`
	Differences     []Difference           `json:"differences,omitempty"`
	Baseline        string                 `json:"baseline,omitempty"`
	ReplayOf        string                 `json:"replay_of,omitempty"`
}

type Selection struct {
	Providers []string `json:"providers"`
	Cases     []string `json:"cases,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Split     string   `json:"split,omitempty"`
	Repeat    int      `json:"repeat"`
}

type Options struct {
	Mode            string
	Providers       []string
	Cases           []string
	Tags            []string
	Split           string
	Repeat          int
	CodeVersion     string
	AllowLive       bool
	APIKey          string
	FastModel       string
	CapableModel    string
	FastEffort      config.ReasoningEffort
	CapableEffort   config.ReasoningEffort
	MaxRequests     int
	MaxTokens       int
	MaxOutputTokens int
	InputRate       *float64
	OutputRate      *float64
	DatabaseURL     string
	Replay          *Report
	Baseline        *Report
	// Transport is injected by tests; offline/replay never forward to it.
	Transport http.RoundTripper
	// Progress receives synchronous execution updates; it is not saved in reports.
	Progress func(ProgressEvent)
}
