package domain

type Station struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	LineName string `json:"line_name"`
}

type FoundItem struct {
	ID          int64    `json:"id"`
	FoundDate   string   `json:"found_date"`
	Station     string   `json:"station"`
	Location    string   `json:"location"`
	Category    string   `json:"category"`
	Color       string   `json:"color"`
	Brand       string   `json:"brand,omitempty"`
	Description string   `json:"description"`
	Keywords    []string `json:"keywords"`
	Status      string   `json:"status"`
	ImageURL    string   `json:"image_url,omitempty"`
	CreatedAt   string   `json:"created_at,omitempty"`
}

type SearchRequest struct {
	Description string `json:"description"`
	LostDate    string `json:"lost_date"`
	Station     string `json:"station"`
}

type SearchResult struct {
	Item       FoundItem `json:"item"`
	Score      int       `json:"score"`
	Confidence string    `json:"confidence"`
	Reasons    []string  `json:"reasons"`
}

type SearchResponse struct {
	RequestID string `json:"request_id"`
	Found     bool   `json:"found"`
	Message   string `json:"message"`
}

type PublicRequestStatus struct {
	RequestID        string `json:"request_id"`
	Status           string `json:"status"`
	OperatorResponse string `json:"operator_response"`
	RespondedAt      string `json:"responded_at,omitempty"`
}

type CreateFoundItemRequest struct {
	FoundDate   string   `json:"found_date"`
	Station     string   `json:"station"`
	Location    string   `json:"location"`
	Category    string   `json:"category"`
	Color       string   `json:"color"`
	Brand       string   `json:"brand"`
	Description string   `json:"description"`
	Keywords    []string `json:"keywords"`
	ImageURL    string   `json:"image_url"`
}

type UpdateItemStatusRequest struct {
	Status string `json:"status"`
}

type UpdateLostRequestRequest struct {
	Status           string `json:"status"`
	OperatorResponse string `json:"operator_response"`
}

type MatchCandidate struct {
	Rank       int       `json:"rank"`
	Score      int       `json:"score"`
	Confidence string    `json:"confidence"`
	Reasons    []string  `json:"reasons"`
	Item       FoundItem `json:"item"`
}

type LostRequestSummary struct {
	ID               string           `json:"id"`
	Description      string           `json:"description"`
	LostDate         string           `json:"lost_date"`
	Station          string           `json:"station"`
	Status           string           `json:"status"`
	MatchesCount     int              `json:"matches_count"`
	BestMatchScore   int              `json:"best_match_score"`
	Matches          []MatchCandidate `json:"matches"`
	OperatorResponse string           `json:"operator_response"`
	RespondedAt      string           `json:"responded_at,omitempty"`
	CreatedAt        string           `json:"created_at"`
}
