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
	ErrNoDJ               Key = "err.no_dj"
)

// Library errors
const (
	ErrLocationPath         Key = "err.location_path"
	ErrLocationMissing      Key = "err.location_missing"
	ErrLocationNotWritable  Key = "err.location_not_writable"
	ErrLocationUnavailable  Key = "err.location_unavailable"
	ErrLocationOverlap      Key = "err.location_overlap"
	ErrLocationFilled       Key = "err.location_filled"
	ErrImportOverlap        Key = "err.import_overlap"
	ErrImportIsStorage      Key = "err.import_is_storage"
	ErrImportNotWritable    Key = "err.import_not_writable"
	ErrFolderBusy           Key = "err.folder_busy"
	ErrDuplicateUnreachable Key = "err.duplicate_unreachable"
	LogImportChanged        Key = "log.import_changed"
	ErrLocationNotEmpty     Key = "err.location_not_empty"
	ErrCheckRunning         Key = "err.check_running"
	ErrNoLocation           Key = "err.no_location"
	ErrNoSpace              Key = "err.no_space"
	ErrUploadsBusy          Key = "err.uploads_busy"
	ErrUploadTooLarge       Key = "err.upload_too_large"
	ErrUploadIncomplete     Key = "err.upload_incomplete"
	ErrLengthRequired       Key = "err.length_required"
	ErrMediaFormat          Key = "err.media_format"
	ErrMediaUnreadable      Key = "err.media_unreadable"
	ErrDuplicate            Key = "err.duplicate"
	ErrDuplicateRemoved     Key = "err.duplicate_removed"
	ErrNameTaken            Key = "err.name_taken"
	ErrNotRemoved           Key = "err.not_removed"
	ErrReplaceRemoved       Key = "err.replace_removed"
	ErrMediaBroken          Key = "err.media_broken"
	ErrCuts                 Key = "err.cuts"
	ErrPlaylistKind         Key = "err.playlist_kind"
	ErrPlaylistInUse        Key = "err.playlist_in_use"
	ErrPlaylistForStream    Key = "err.playlist_for_stream"
	ErrDefaultCategory      Key = "err.default_category"
	ErrDefaultPlaylist      Key = "err.default_playlist"
	ErrTimes                Key = "err.times"
	ErrDateRange            Key = "err.date_range"
	ErrInsertRule           Key = "err.insert_rule"
	ErrTooManyRules         Key = "err.too_many_rules"
	ErrUnknownMedia         Key = "err.unknown_media"
	ErrNotPlaying           Key = "err.not_playing"
	ErrNotWaiting           Key = "err.not_waiting"
)

// Messages to DJs, listeners and in events
const (
	DJAuthFailed        Key = "dj.auth_failed"
	DJNotAllowed        Key = "dj.not_allowed"
	DJStreamBusy        Key = "dj.stream_busy"
	DJSlotReserved      Key = "dj.slot_reserved"
	DJBlocked           Key = "dj.blocked"
	DJRateLimited       Key = "dj.rate_limited"
	DJBadMessage        Key = "dj.bad_message"
	DJUnsupportedFormat Key = "dj.unsupported_format"
	DJTooFast           Key = "dj.too_fast"
	DJReplaced          Key = "dj.replaced"
	DJDecoderFailed     Key = "dj.decoder_failed"
	DJStreamStopped     Key = "dj.stream_stopped"
	DJNoAudio           Key = "dj.no_audio"
	ListenerFull        Key = "listener.full"
	ListenerNoEncoder   Key = "listener.no_encoder"
	ListenerBadRequest  Key = "listener.bad_request"
	ListenerVariants    Key = "listener.variant_limit"
	ErrStatisticsRange  Key = "error.statistics_range"
	ErrStatisticsSize   Key = "error.statistics_size"
	GeoipNotConfigured  Key = "geoip.not_configured"
	GeoipThrottled      Key = "geoip.throttled"
	GeoipUnauthorized   Key = "geoip.unauthorized"
	GeoipStatus         Key = "geoip.status"
	GeoipDownload       Key = "geoip.download"
	GeoipChecksum       Key = "geoip.checksum"
	GeoipInvalid        Key = "geoip.invalid"
	GeoipOutdated       Key = "geoip.outdated"
	LogStatsFailed      Key = "log.statistics_failed"
	LogStatsLost        Key = "log.statistics_lost"
	LogGeoipFailed      Key = "log.geoip_failed"
	EventNoProgram      Key = "event.no_program"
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
	LogStreamStarted Key = "log.stream_started"
	LogStreamStopped Key = "log.stream_stopped"
	LogStreamFailed  Key = "log.stream_failed"
	LogEncoderFailed Key = "log.encoder_failed"
	LogDecoderFailed Key = "log.decoder_failed"
	LogStreamLate    Key = "log.stream_late"
	LogDJConnected   Key = "log.dj_connected"
	LogDJLeft        Key = "log.dj_left"
	LogLibraryFailed Key = "log.library_failed"
	LogMediaFailed   Key = "log.media_failed"
	LogAutoDJFailed  Key = "log.autodj_failed"
	LogReplacedLeft  Key = "log.replaced_left"
)

// Command line and configuration
const (
	CLIUsage         Key = "cli.usage"
	CLIAdminCreated  Key = "cli.admin_created"
	CfgInvalidPort   Key = "cfg.invalid_port"
	CfgDBPassword    Key = "cfg.db_password"
	CfgAdminKeyShort Key = "cfg.admin_key_short"
	CfgLanguage      Key = "cfg.language"
	CLIDJUsage       Key = "cli.dj_usage"
	CLIDJPassword    Key = "cli.dj_password"
	CLIDJOnAir       Key = "cli.dj_on_air"
	CLIDJDone        Key = "cli.dj_done"
	CLIDJFailed      Key = "cli.dj_failed"
	CLIDJConnected   Key = "cli.dj_connected"
	CLIDJWaiting     Key = "cli.dj_waiting"
	CLIDJStalled     Key = "cli.dj_stalled"
)

var catalog = map[Key]text{
	ErrNoDJ: {"No DJ is connected to this stream", "Mit diesem Stream ist kein DJ verbunden"},

	ErrLocationPath:         {"The path must be a directory below the media directory, without \"..\" and hidden parts", "Der Pfad muss ein Ordner unterhalb des Medienordners sein, ohne \"..\" und versteckte Teile"},
	ErrLocationMissing:      {"The directory %q does not exist", "Den Ordner %q gibt es nicht"},
	ErrLocationNotWritable:  {"The directory %q is not writable", "Der Ordner %q ist nicht beschreibbar"},
	ErrLocationUnavailable:  {"The storage location %q is not available (not mounted?)", "Der Speicherort %q ist nicht erreichbar (nicht eingehängt?)"},
	ErrLocationOverlap:      {"The directory overlaps with the storage location %q", "Der Ordner überschneidet sich mit dem Speicherort %q"},
	ErrLocationFilled:       {"The directory %q is not empty; only the server stores files in a storage location, so use it as an import folder instead", "Der Ordner %q ist nicht leer; in einem Speicherort legt nur der Server Dateien ab, nutze ihn als Import-Ordner"},
	ErrImportOverlap:        {"The directory overlaps with the import folder %q; use separate directories next to each other, such as import/music and import/jingles", "Der Ordner überschneidet sich mit dem Import-Ordner %q; nutze getrennte Ordner nebeneinander, z. B. import/music und import/jingles"},
	ErrImportIsStorage:      {"The directory %q is a storage location", "Der Ordner %q ist ein Speicherort"},
	ErrImportNotWritable:    {"The directory %q is not writable; files must be removed from an import folder", "Der Ordner %q ist nicht beschreibbar; aus einem Import-Ordner müssen Dateien entfernt werden können"},
	ErrFolderBusy:           {"The folder is in use by an upload, import or check; try again later", "Der Ordner wird gerade von einem Upload, Import oder einer Prüfung benutzt; bitte später erneut versuchen"},
	ErrDuplicateUnreachable: {"The library already has this recording, but its storage location is not available", "Diese Aufnahme ist schon in der Bibliothek, aber ihr Speicherort ist nicht erreichbar"},
	LogImportChanged:        {"imported file changed, it was not deleted", "importierte Datei wurde verändert, sie wurde nicht gelöscht"},
	ErrLocationNotEmpty:     {"The storage location still holds titles; add remove_media=true to remove their entries", "Der Speicherort enthält noch Titel; mit remove_media=true werden deren Einträge entfernt"},
	ErrCheckRunning:         {"A check of this location is already running", "Dieser Speicherort wird bereits geprüft"},
	ErrNoLocation:           {"No writable storage location is available", "Kein beschreibbarer Speicherort ist erreichbar"},
	ErrNoSpace:              {"No storage location has enough free space", "Kein Speicherort hat genug freien Platz"},
	ErrUploadsBusy:          {"Too many uploads at the same time, try again", "Zu viele Uploads gleichzeitig, bitte erneut versuchen"},
	ErrUploadTooLarge:       {"The file is larger than %d MB", "Die Datei ist größer als %d MB"},
	ErrUploadIncomplete:     {"The upload was not completed", "Der Upload wurde nicht vollständig übertragen"},
	ErrLengthRequired:       {"The upload needs a Content-Length", "Der Upload braucht ein Content-Length"},
	ErrMediaFormat:          {"Not a supported audio file (MP3, AAC, M4A, FLAC, WAV, AIFF, Ogg, Opus)", "Keine unterstützte Audiodatei (MP3, AAC, M4A, FLAC, WAV, AIFF, Ogg, Opus)"},
	ErrMediaUnreadable:      {"The file of the title cannot be read", "Die Datei des Titels kann nicht gelesen werden"},
	ErrDuplicate:            {"The library already contains this file", "Diese Datei ist schon in der Bibliothek"},
	ErrDuplicateRemoved:     {"This file was removed from the library; restore it instead", "Diese Datei wurde aus der Bibliothek entfernt; bitte wiederherstellen"},
	ErrNameTaken:            {"No free file name left for this upload", "Kein freier Dateiname für diesen Upload"},
	ErrNotRemoved:           {"The title was not removed", "Der Titel wurde nicht entfernt"},
	ErrReplaceRemoved:       {"A removed title has to be restored first", "Ein entfernter Titel muss erst wiederhergestellt werden"},
	ErrMediaBroken:          {"The file could not be analysed; nothing was changed", "Die Datei ließ sich nicht analysieren; nichts wurde geändert"},
	ErrCuts:                 {"end_cut_ms must be after start_cut_ms and within the title", "end_cut_ms muss nach start_cut_ms liegen und innerhalb des Titels"},
	ErrPlaylistKind:         {"A playlist of categories has no single entries and is always shuffled", "Eine Kategorie-Playlist hat keine einzelnen Einträge und spielt immer zufällig"},
	ErrPlaylistInUse:        {"The playlist is used by a stream, a schedule or an insert", "Die Playlist wird von einem Stream, Zeitplan oder Einschub verwendet"},
	ErrPlaylistForStream:    {"The playlist must be shared or belong to the stream", "Die Playlist muss gemeinsam sein oder zum Stream gehören"},
	ErrUnknownMedia:         {"Unknown title", "Unbekannter Titel"},
	ErrDefaultCategory:      {"The default category cannot be deleted", "Die Standard-Kategorie kann nicht gelöscht werden"},
	ErrDefaultPlaylist:      {"The default playlist cannot be deleted, stays shared and keeps the default category", "Die Standard-Playlist kann nicht gelöscht werden, bleibt gemeinsam und behält die Standard-Kategorie"},
	ErrTimes:                {"start_time and end_time belong together and differ", "start_time und end_time gehören zusammen und sind verschieden"},
	ErrDateRange:            {"to_date must not be before from_date", "to_date darf nicht vor from_date liegen"},
	ErrInsertRule:           {"Set exactly one of every_minutes, every_songs and at_minutes", "Genau eines von every_minutes, every_songs und at_minutes angeben"},
	ErrTooManyRules:         {"A stream can have %d of them at most", "Ein Stream kann davon höchstens %d haben"},
	ErrNotPlaying:           {"The AutoDJ is not playing a title on this stream", "Der AutoDJ spielt auf diesem Stream gerade keinen Titel"},
	ErrNotWaiting:           {"No DJ is waiting on this stream", "Auf diesem Stream wartet kein DJ"},

	LogLibraryFailed: {"library operation failed", "Vorgang in der Bibliothek fehlgeschlagen"},
	LogMediaFailed:   {"title cannot be used", "Titel kann nicht verwendet werden"},
	LogAutoDJFailed:  {"AutoDJ problem", "Problem im AutoDJ"},
	LogReplacedLeft:  {"the replaced file could not be deleted", "die ersetzte Datei konnte nicht gelöscht werden"},

	DJAuthFailed:        {"Wrong user name or password", "Benutzername oder Passwort ist falsch"},
	DJNotAllowed:        {"You are not allowed to send to this stream", "Du darfst auf diesem Stream nicht senden"},
	DJStreamBusy:        {"Another DJ is sending to this stream", "Auf diesem Stream sendet bereits ein anderer DJ"},
	DJSlotReserved:      {"The stream is reserved for a DJ who was disconnected", "Der Stream ist für einen DJ reserviert, dessen Verbindung abgebrochen ist"},
	DJBlocked:           {"You were disconnected and are blocked for a moment", "Du wurdest getrennt und bist kurz gesperrt"},
	DJRateLimited:       {"Too many attempts, try again later", "Zu viele Versuche, bitte später erneut"},
	DJBadMessage:        {"Invalid message", "Ungültige Nachricht"},
	DJUnsupportedFormat: {"The audio format is not supported or the data does not match it", "Das Audioformat wird nicht unterstützt oder passt nicht zu den Daten"},
	DJTooFast:           {"Audio arrives faster than it plays", "Das Audio kommt schneller an, als es abgespielt wird"},
	DJReplaced:          {"A newer connection of yours took over; do not reconnect automatically", "Eine neuere Verbindung von dir hat übernommen; nicht automatisch neu verbinden"},
	DJDecoderFailed:     {"Processing the audio failed, please reconnect", "Die Audioverarbeitung ist fehlgeschlagen, bitte neu verbinden"},
	DJStreamStopped:     {"The stream was stopped", "Der Stream wurde gestoppt"},
	DJNoAudio:           {"No audio arrived for too long", "Zu lange kein Audio angekommen"},
	ListenerFull:        {"Too many listeners, try again later", "Zu viele Hörer, bitte später erneut"},
	ListenerNoEncoder:   {"This quality is not available at the moment", "Diese Qualität ist gerade nicht verfügbar"},
	ListenerBadRequest:  {"This stream does not offer this format or bitrate (mp3, aac or opus with 128, 192, 256 or 320)", "Dieser Stream bietet dieses Format oder diese Bitrate nicht an (mp3, aac oder opus mit 128, 192, 256 oder 320)"},
	ListenerVariants:    {"Too many different qualities from your address", "Zu viele verschiedene Qualitäten von deiner Adresse"},
	ErrStatisticsRange:  {"from must be before to", "from muss vor to liegen"},
	ErrStatisticsSize:   {"Too many entries; choose a shorter span or a coarser interval", "Zu viele Einträge; wähle einen kürzeren Zeitraum oder ein gröberes Intervall"},
	GeoipNotConfigured:  {"No MaxMind account is set", "Es ist kein MaxMind-Konto hinterlegt"},
	GeoipThrottled:      {"A check was requested less than a minute ago", "Vor weniger als einer Minute wurde schon eine Prüfung angefordert"},
	GeoipUnauthorized:   {"MaxMind refused the account ID or license key", "MaxMind hat Konto-ID oder Lizenzschlüssel abgelehnt"},
	GeoipStatus:         {"MaxMind answered with status %s", "MaxMind hat mit Status %s geantwortet"},
	GeoipDownload:       {"The download from MaxMind failed", "Der Download von MaxMind ist fehlgeschlagen"},
	GeoipChecksum:       {"The checksum of the download does not match", "Die Prüfsumme des Downloads stimmt nicht"},
	GeoipInvalid:        {"The download is not a usable country database", "Der Download ist keine brauchbare Länderdatenbank"},
	GeoipOutdated:       {"The country database was older than 30 days and was discarded", "Die Länderdatenbank war älter als 30 Tage und wurde verworfen"},
	EventNoProgram:      {"No program, silence is being sent", "Kein Programm, es wird Stille gesendet"},

	LogStreamStarted: {"stream started", "Stream gestartet"},
	LogStreamStopped: {"stream stopped", "Stream gestoppt"},
	LogStreamFailed:  {"stream could not be started", "Stream konnte nicht gestartet werden"},
	LogEncoderFailed: {"encoder failed", "Encoder ist ausgefallen"},
	LogDecoderFailed: {"decoder failed", "Decoder ist ausgefallen"},
	LogStreamLate:    {"the stream fell behind, audio was skipped", "Der Stream kam nicht nach, Ton wurde ausgelassen"},
	LogStatsFailed:   {"writing the listener statistics failed", "Die Hörerstatistik konnte nicht geschrieben werden"},
	LogStatsLost:     {"listener statistics were discarded, the database was away too long", "Hörerstatistik verworfen, die Datenbank war zu lange nicht erreichbar"},
	LogGeoipFailed:   {"the country database could not be updated", "Die Länderdatenbank konnte nicht aktualisiert werden"},
	LogDJConnected:   {"DJ connected", "DJ verbunden"},
	LogDJLeft:        {"DJ disconnected", "DJ getrennt"},

	CLIDJUsage: {
		"Usage: djclient -url wss://host:port/live -user NAME [flags] FILE|-\n\nA file is converted and sent in real time (needs ffmpeg).\n\"-\" sends standard input as it is; it must already be in -format.\nThe password is read from TONVEIL_DJ_PASSWORD or asked for.\n",
		"Aufruf: djclient -url wss://host:port/live -user NAME [Optionen] DATEI|-\n\nEine Datei wird umgewandelt und in Echtzeit gesendet (braucht ffmpeg).\n\"-\" sendet die Standardeingabe unverändert; sie muss schon im Format -format sein.\nDas Passwort kommt aus TONVEIL_DJ_PASSWORD oder wird abgefragt.\n",
	},
	CLIDJPassword:  {"Password: ", "Passwort: "},
	CLIDJOnAir:     {"On air: %s", "On air: %s"},
	CLIDJConnected: {"Connected to %s", "Verbunden mit %s"},
	CLIDJWaiting:   {"Waiting, on air in about %d s", "Warten, on air in etwa %d s"},
	CLIDJStalled: {
		"No audio arrives at the server, something else plays",
		"Beim Server kommt kein Ton an, es läuft etwas anderes",
	},
	CLIDJDone:             {"Finished, signed off", "Fertig, abgemeldet"},
	CLIDJFailed:           {"djclient failed: %s", "djclient ist fehlgeschlagen: %s"},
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
