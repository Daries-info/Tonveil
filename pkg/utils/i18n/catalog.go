package i18n

// API errors
const (
	ErrUnauthorized       Key = "err.unauthorized"
	ErrForbidden          Key = "err.forbidden"
	ErrNotFound           Key = "err.not_found"
	ErrMethodNotAllowed   Key = "err.method_not_allowed"
	ErrTooLarge           Key = "err.too_large"
	ErrConflict           Key = "err.conflict"
	ErrInvalidConstraint  Key = "err.invalid_constraint"
	ErrPortInUse          Key = "err.port_in_use"
	ErrPortOutsideRange   Key = "err.port_outside_range"
	ErrPortsEqual         Key = "err.ports_equal"
	ErrPortRangeExhausted Key = "err.port_range_exhausted"
	ErrLastAdminKey       Key = "err.last_admin_key"
	ErrRateLimited        Key = "err.rate_limited"
	ErrInternal           Key = "err.internal"
	ErrUnavailable        Key = "err.unavailable"
	ErrValidation         Key = "err.validation"
	ErrValidationField    Key = "err.validation_field"
	ErrTimezone           Key = "err.timezone"
	ErrBlankName          Key = "err.blank_name"
	ErrAllStreamsConflict Key = "err.all_streams_conflict"
	ErrAdminRestricted    Key = "err.admin_restricted"
	ErrExpiryPast         Key = "err.expiry_past"
	ErrPortRangeOrder     Key = "err.port_range_order"
	ErrCertificate        Key = "err.certificate"
	ErrNeedsWebSocket     Key = "err.needs_websocket"
	ErrTooSlow            Key = "err.too_slow"
)

// Log messages
const (
	LogStarted       Key = "log.started"
	LogStopping      Key = "log.stopping"
	LogNoAdmin       Key = "log.no_admin"
	LogSelfSigned    Key = "log.self_signed"
	LogRequest       Key = "log.request"
	LogRequestFailed Key = "log.request_failed"
	LogFailed        Key = "log.failed"
)

// Command line and configuration
const (
	CLIUsage         Key = "cli.usage"
	CLIAdminCreated  Key = "cli.admin_created"
	CfgInvalidPort   Key = "cfg.invalid_port"
	CfgDBPassword    Key = "cfg.db_password"
	CfgAdminKeyShort Key = "cfg.admin_key_short"
	CfgLanguage      Key = "cfg.language"
)

var catalog = map[Key]text{
	ErrUnauthorized:       {"Missing, invalid, expired or revoked API key", "API-Schlüssel fehlt, ist ungültig, abgelaufen oder widerrufen"},
	ErrForbidden:          {"Your API key lacks the required permission", "Dem API-Schlüssel fehlt das nötige Recht"},
	ErrNotFound:           {"Not found", "Nicht gefunden"},
	ErrMethodNotAllowed:   {"Method not allowed", "Methode nicht erlaubt"},
	ErrTooLarge:           {"Request body is too large", "Die Anfrage ist zu groß"},
	ErrConflict:           {"An entry with this value already exists", "Ein Eintrag mit diesem Wert existiert bereits"},
	ErrInvalidConstraint:  {"Invalid value (%s)", "Ungültiger Wert (%s)"},
	ErrPortInUse:          {"Port %d is already in use", "Port %d ist bereits belegt"},
	ErrPortOutsideRange:   {"Port %d is outside the range %d-%d", "Port %d liegt außerhalb des Bereichs %d-%d"},
	ErrPortsEqual:         {"DJ port and listener port must differ", "DJ-Port und Listener-Port müssen verschieden sein"},
	ErrPortRangeExhausted: {"No free port left in the configured range", "Kein freier Port mehr im eingestellten Bereich"},
	ErrLastAdminKey:       {"The last admin key cannot be revoked", "Der letzte Admin-Schlüssel kann nicht widerrufen werden"},
	ErrRateLimited:        {"Too many failed attempts, try again later", "Zu viele Fehlversuche, später erneut versuchen"},
	ErrInternal:           {"Internal server error", "Interner Serverfehler"},
	ErrUnavailable:        {"Database is not reachable", "Datenbank nicht erreichbar"},
	ErrValidation:         {"Invalid request", "Ungültige Anfrage"},
	ErrValidationField:    {"Invalid value for %q (rule: %s)", "Ungültiger Wert für %q (Regel: %s)"},
	ErrTimezone:           {"Unknown time zone %q", "Unbekannte Zeitzone %q"},
	ErrBlankName:          {"The name must not be blank", "Der Name darf nicht leer sein"},
	ErrAllStreamsConflict: {"all_streams cannot be true when stream_ids are given", "all_streams darf nicht true sein, wenn stream_ids angegeben sind"},
	ErrAdminRestricted:    {"An admin key cannot be restricted to streams", "Ein Admin-Schlüssel lässt sich nicht auf Streams beschränken"},
	ErrExpiryPast:         {"expires_at must be in the future", "expires_at muss in der Zukunft liegen"},
	ErrPortRangeOrder:     {"port_range_min must be lower than port_range_max", "port_range_min muss kleiner als port_range_max sein"},
	ErrCertificate:        {"Certificate or private key cannot be used", "Zertifikat oder privater Schlüssel sind nicht verwendbar"},
	ErrNeedsWebSocket:     {"This endpoint requires a WebSocket upgrade", "Dieser Endpunkt verlangt ein WebSocket-Upgrade"},

	ErrTooSlow: {"Events were read too slowly, reconnect", "Ereignisse zu langsam gelesen, neu verbinden"},

	LogStarted:       {"API is listening", "API lauscht"},
	LogStopping:      {"Shutting down", "Wird beendet"},
	LogNoAdmin:       {"No admin key available: set ADMIN_API_KEY or run 'server reset-admin'", "Kein Admin-Schlüssel vorhanden: ADMIN_API_KEY setzen oder 'server reset-admin' ausführen"},
	LogSelfSigned:    {"Created a self-signed certificate", "Selbstsigniertes Zertifikat erzeugt"},
	LogRequest:       {"Request", "Anfrage"},
	LogRequestFailed: {"Request failed", "Anfrage fehlgeschlagen"},
	LogFailed:        {"Stopped with an error", "Mit Fehler beendet"},

	CLIUsage: {
		"Usage: server <command> [options]\n\nCommands:\n  serve        start the server\n  reset-admin  create a new admin key\n\nOptions:\n  -lang en|de  system language (default: TONVEIL_LANG or en)\n  -bind ADDR   serve: address to listen on (default: all)",
		"Aufruf: server <Befehl> [Optionen]\n\nBefehle:\n  serve        Server starten\n  reset-admin  neuen Admin-Schlüssel erzeugen\n\nOptionen:\n  -lang en|de  Systemsprache (Standard: TONVEIL_LANG oder en)\n  -bind ADR    serve: Adresse zum Lauschen (Standard: alle)",
	},
	CLIAdminCreated:  {"New admin key (shown only once):", "Neuer Admin-Schlüssel (wird nur einmal angezeigt):"},
	CfgInvalidPort:   {"%s: invalid port %q", "%s: ungültiger Port %q"},
	CfgDBPassword:    {"DB_PASSWORD is missing", "DB_PASSWORD fehlt"},
	CfgAdminKeyShort: {"ADMIN_API_KEY needs at least %d characters", "ADMIN_API_KEY braucht mindestens %d Zeichen"},
	CfgLanguage:      {"unsupported language %q, use en or de", "nicht unterstützte Sprache %q, möglich sind en und de"},
}
