package domain

// ApartmentSettings is restricted to the owner management and startup validation paths.
type ApartmentSettings struct {
	Apartment
	Address, Instructions, LockboxCode, SSID, Password, Rules string
	Active                                                    bool
}
type ManagedFAQ struct {
	ID, ApartmentID  int64
	Question, Answer string
}
type ApartmentSession struct {
	UserID, ApartmentID, FAQID, ExpiresAt int64
	Step, Field, Value, Question, Nonce   string
}

// ApartmentColumns is an explicit SQL identifier allowlist, never user-provided SQL.
var ApartmentColumns = map[string]string{
	"name": "name", "timezone": "timezone", "address": "address", "instructions": "check_in_instructions",
	"code": "lockbox_code", "ssid": "wifi_ssid", "password": "wifi_password", "rules": "house_rules", "active": "is_active",
}
