package domain

type AccessSection string

const (
	AddressSection AccessSection = "address"
	CheckinSection AccessSection = "checkin"
	WiFiSection    AccessSection = "wifi"
	RulesSection   AccessSection = "rules"
	FAQSection     AccessSection = "faq"
)

type FAQ struct{ Question, Answer string }

// StayDetails is never part of a public Booking or a log entry.
type StayDetails struct {
	Address, Instructions, LockboxCode, SSID, Password, Rules string
	FAQ                                                       []FAQ
}
