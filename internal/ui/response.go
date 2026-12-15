package ui

// Response is the top-level UI document returned by Sofra.
type Response struct {
	Version string  `json:"version"`
	Blocks  []Block `json:"blocks"`
	Audit   Audit   `json:"audit"`
}

type Audit struct {
	UserID   string   `json:"user_id"`
	Intent   string   `json:"intent"`
	Decision string   `json:"decision"`
	KBDocIDs []string `json:"kb_doc_ids,omitempty"`
}

// Block permits different component types in one response. The unexported
// method restricts implementations to this package's UI components.
type Block interface {
	isBlock()
}

type CartSummary struct {
	Type           string     `json:"type"`
	RestaurantID   string     `json:"restaurant_id"`
	RestaurantName string     `json:"restaurant_name"`
	ETAMin         int        `json:"eta_min"`
	Items          []CartItem `json:"items"`
	SubtotalTRY    int64      `json:"subtotal_try"`
	DeliveryFeeTRY int64      `json:"delivery_fee_try"`
	TotalTRY       int64      `json:"total_try"`
	MinOrderTRY    int64      `json:"min_order_try"`
	MeetsMinimum   bool       `json:"meets_minimum"`
}

// PriceTRY is the unit price, not the quantity-multiplied line total.
type CartItem struct {
	Name     string `json:"name"`
	Qty      int    `json:"qty"`
	PriceTRY int64  `json:"price_try"`
}

type Text struct {
	Type     string `json:"type"`
	Markdown string `json:"markdown"`
}

type RestaurantCard struct {
	Type           string  `json:"type"`
	RestaurantID   string  `json:"restaurant_id"`
	Name           string  `json:"name"`
	Cuisine        string  `json:"cuisine"`
	Rating         float64 `json:"rating"`
	District       string  `json:"district"`
	DeliveryFeeTRY int64   `json:"delivery_fee_try"`
	MinOrderTRY    int64   `json:"min_order_try"`
	ETAMin         int     `json:"eta_min"`
}

// MenuItem preserves current price and eligibility flags, including false values.
type MenuItem struct {
	Type          string `json:"type"`
	ItemID        string `json:"item_id"`
	Name          string `json:"name"`
	PriceTRY      int64  `json:"price_try"`
	Available     bool   `json:"available"`
	AgeRestricted bool   `json:"age_restricted"`
	Category      string `json:"category"`
}

type Error struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// OrderSummary displays stored order facts without inventing an ETA.
type OrderSummary struct {
	Type       string `json:"type"`
	OrderID    string `json:"order_id"`
	Restaurant string `json:"restaurant"`
	TotalTRY   int64  `json:"total_try"`
	Status     string `json:"status"`
}

// VerificationGate describes the first failed trusted business check.
type VerificationGate struct {
	Type        string `json:"type"`
	Requirement string `json:"requirement"`
	Reason      string `json:"reason"`
	CTA         string `json:"cta"`
}

// ConfirmationPrompt presents a server-issued approval for a separate turn.
type ConfirmationPrompt struct {
	Type         string         `json:"type"`
	Action       string         `json:"action"`
	Summary      string         `json:"summary"`
	Params       map[string]any `json:"params"`
	ConfirmToken string         `json:"confirm_token"`
	ExpiresAt    string         `json:"expires_at"`
}

func (CartSummary) isBlock()    {}
func (Text) isBlock()           {}
func (Error) isBlock()          {}
func (RestaurantCard) isBlock() {}
func (MenuItem) isBlock()       {}
func (OrderSummary) isBlock()   {}

func (VerificationGate) isBlock()   {}
func (ConfirmationPrompt) isBlock() {}
