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
	ErrNoLocationConfigured Key = "err.no_location_configured"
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
	ErrUnknownReference     Key = "err.unknown_reference"
	ErrItemsOneOf           Key = "err.items_one_of"
	ErrPlaylistChanged      Key = "err.playlist_changed"
	ErrNotPlaying           Key = "err.not_playing"
	ErrNotWaiting           Key = "err.not_waiting"
	ErrChanged              Key = "err.changed"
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
	LogVersion       Key = "log.version"
	LogStopping      Key = "log.stopping"
	LogNoAdmin       Key = "log.no_admin"
	LogSuperuser     Key = "log.superuser"
	LogSelfSigned    Key = "log.self_signed"
	LogCertificate   Key = "log.certificate"
	LogRequest       Key = "log.request"
	LogRequestFailed Key = "log.request_failed"
	LogAuditFailed   Key = "log.audit_failed"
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
	LogTotalsFailed  Key = "log.totals_failed"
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

// Backup
const (
	ErrBackupNotConfigured      Key = "err.backup_not_configured"
	ErrBackupRunning            Key = "err.backup_running"
	ErrBackupTarget             Key = "err.backup_target"
	ErrBackupNotWritable        Key = "err.backup_not_writable"
	ErrBackupNoMarker           Key = "err.backup_no_marker"
	ErrBackupForeign            Key = "err.backup_foreign"
	ErrBackupOverlap            Key = "err.backup_overlap"
	ErrBackupPath               Key = "err.backup_path"
	ErrBackupPassphrase         Key = "err.backup_passphrase"
	ErrBackupOldPassphrase      Key = "err.backup_old_passphrase"
	ErrBackupWrongPassphrase    Key = "err.backup_wrong_passphrase"
	ErrBackupSettings           Key = "err.backup_settings"
	ErrBackupNoSnapshot         Key = "err.backup_no_snapshot"
	ErrBackupDamaged            Key = "err.backup_damaged"
	ErrBackupDamagedFiles       Key = "err.backup_damaged_files"
	ErrBackupNewer              Key = "err.backup_newer"
	ErrBackupUnencrypted        Key = "err.backup_unencrypted"
	ErrBackupRenamed            Key = "err.backup_renamed"
	ErrBackupServerRunning      Key = "err.backup_server_running"
	ErrBackupNotEmpty           Key = "err.backup_not_empty"
	ErrBackupInterrupted        Key = "err.backup_interrupted"
	ErrBackupLogin              Key = "err.backup_login"
	ErrBackupHostKeyChanged     Key = "err.backup_host_key_changed"
	ErrBackupHostKeyUnconfirmed Key = "err.backup_host_key_unconfirmed"
	CLIRestorePassword          Key = "cli.restore_password"
	CLIRestoreHostKey           Key = "cli.restore_host_key"
	LogBackupDone               Key = "log.backup_done"
	LogBackupFailed             Key = "log.backup_failed"
	BackupUnreadable            Key = "backup.unreadable"
	BackupDiffers               Key = "backup.differs"
	BackupPruneFailed           Key = "backup.prune_failed"
	BackupPruneKept             Key = "backup.prune_kept"
	BackupLocationGone          Key = "backup.location_gone"
	CLISnapshot                 Key = "cli.snapshot"
	CLIRestoreSnapshot          Key = "cli.restore_snapshot"
	CLIRestorePassphrase        Key = "cli.restore_passphrase"
	CLIRestoreDatabase          Key = "cli.restore_database"
	CLIRestoreFiles             Key = "cli.restore_files"
	CLIRestoreAsk               Key = "cli.restore_ask"
	CLIRestoreNoLocation        Key = "cli.restore_no_location"
	CLIRestoreCounts            Key = "cli.restore_counts"
	CLIRestoreOld               Key = "cli.restore_old"
	CLIRestoreDone              Key = "cli.restore_done"
	CLIVerifyDamaged            Key = "cli.verify_damaged"
	CLIVerifyDone               Key = "cli.verify_done"
)

// Texts of the command line program tonveil.
const (
	CtlUsage                  Key = "ctl.usage"
	CtlUsageHint              Key = "ctl.usage_hint"
	CtlGroupSetup             Key = "ctl.group_setup"
	CtlGroupLogin             Key = "ctl.group_login"
	CtlGroupStatus            Key = "ctl.group_status"
	CtlGroupSettings          Key = "ctl.group_settings"
	CtlGroupKeys              Key = "ctl.group_keys"
	CtlGroupStreams           Key = "ctl.group_streams"
	CtlGroupDJs               Key = "ctl.group_djs"
	CtlGroupLocations         Key = "ctl.group_locations"
	CtlGroupImports           Key = "ctl.group_imports"
	CtlGroupTLS               Key = "ctl.group_tls"
	CtlGroupGeoIP             Key = "ctl.group_geo_ip"
	CtlGroupBackup            Key = "ctl.group_backup"
	CtlGroupAPI               Key = "ctl.group_api"
	CtlGroupVersion           Key = "ctl.group_version"
	CtlError                  Key = "ctl.error"
	CtlUsageError             Key = "ctl.usage_error"
	CtlArgumentCount          Key = "ctl.argument_count"
	CtlUnknownCommand         Key = "ctl.unknown_command"
	CtlNoServer               Key = "ctl.no_server"
	CtlNoKey                  Key = "ctl.no_key"
	CtlNotHTTPS               Key = "ctl.not_https"
	CtlCertificate            Key = "ctl.certificate"
	CtlCertificateAsk         Key = "ctl.certificate_ask"
	CtlCertificateChanged     Key = "ctl.certificate_changed"
	CtlCertificateUnconfirmed Key = "ctl.certificate_unconfirmed"
	CtlCertificateRemembered  Key = "ctl.certificate_remembered"
	CtlNewFingerprint         Key = "ctl.new_fingerprint"
	CtlNoConfig               Key = "ctl.no_config"
	CtlAskURL                 Key = "ctl.ask_url"
	CtlAskKey                 Key = "ctl.ask_key"
	CtlAskAdminKey            Key = "ctl.ask_admin_key"
	CtlLoggedIn               Key = "ctl.logged_in"
	CtlLoggedOut              Key = "ctl.logged_out"
	CtlKeyRejected            Key = "ctl.key_rejected"
	CtlNotConfirmed           Key = "ctl.not_confirmed"
	CtlConfirmDelete          Key = "ctl.confirm_delete"
	CtlConfirmRevoke          Key = "ctl.confirm_revoke"
	CtlNotFound               Key = "ctl.not_found"
	CtlAmbiguous              Key = "ctl.ambiguous"
	CtlDone                   Key = "ctl.done"
	CtlNothing                Key = "ctl.nothing"
	CtlUnreadable             Key = "ctl.unreadable"
	CtlSecretArgument         Key = "ctl.secret_argument"
	CtlSecretData             Key = "ctl.secret_data"
	CtlNotJSON                Key = "ctl.not_json"
	CtlNewPassword            Key = "ctl.new_password"
	CtlRepeat                 Key = "ctl.repeat"
	CtlMismatch               Key = "ctl.mismatch"
	CtlShownOnce              Key = "ctl.shown_once"
	CtlLicenseKey             Key = "ctl.license_key"
	CtlTLSFiles               Key = "ctl.tlsfiles"
	CtlEmergencyKey           Key = "ctl.emergency_key"
	CtlPassphrase             Key = "ctl.passphrase"
	CtlOldPassphrase          Key = "ctl.old_passphrase"
	CtlSFTPPassword           Key = "ctl.sftppassword"
	CtlHostKey                Key = "ctl.host_key"
	CtlHostKeyNeeded          Key = "ctl.host_key_needed"
	CtlTestOwner              Key = "ctl.test_owner"
	CtlBackupStarted          Key = "ctl.backup_started"
	CtlBackupResult           Key = "ctl.backup_result"
	CtlBackupFailed           Key = "ctl.backup_failed"
	CtlStatusServer           Key = "ctl.status_server"
	CtlStatusKey              Key = "ctl.status_key"
	CtlStatusBackupOff        Key = "ctl.status_backup_off"
	CtlStatusBackup           Key = "ctl.status_backup"
	CtlSetupAdmin             Key = "ctl.setup_admin"
	CtlSetupKeyLost           Key = "ctl.setup_key_lost"
	CtlSetupStored            Key = "ctl.setup_stored"
	CtlSetupKeyNotStored      Key = "ctl.setup_key_not_stored"
	CtlSetupSecret            Key = "ctl.setup_secret"
	CtlSetupExists            Key = "ctl.setup_exists"
	CtlSetupLocation          Key = "ctl.setup_location"
	CtlSetupStream            Key = "ctl.setup_stream"
	CtlSetupDJ                Key = "ctl.setup_dj"
	CtlSetupStarted           Key = "ctl.setup_started"
	CtlSetupDone              Key = "ctl.setup_done"
)

var catalog = map[Key]text{
	CtlUsage:                  {"Usage: tonveil [options] <command> [arguments]\n\nOptions, before or after the command:\n  --url URL          server, e.g. https://radio.example:9443\n  --fingerprint HEX  certificate of the server, if it is self-signed\n  --config FILE      where login stores its data\n  --json             answers as JSON\n  --lang en|de       language\n\nCommands:", "Aufruf: tonveil [Optionen] <Befehl> [Argumente]\n\nOptionen, vor oder nach dem Befehl:\n  --url URL          Server, z. B. https://radio.example:9443\n  --fingerprint HEX  Zertifikat des Servers, falls selbstsigniert\n  --config DATEI     wo login seine Daten ablegt\n  --json             Antworten als JSON\n  --lang en|de       Sprache\n\nBefehle:"},
	CtlUsageHint:              {"Values are given as KEY=VALUE with the field names of the API; lists with commas, \"none\" for no value.", "Werte werden als SCHLÜSSEL=WERT mit den Feldnamen der API angegeben; Listen mit Kommas, \"none\" für keinen Wert."},
	CtlGroupSetup:             {"First setup, step by step", "Ersteinrichtung, Schritt für Schritt"},
	CtlGroupLogin:             {"Log in and out", "An- und abmelden"},
	CtlGroupStatus:            {"Overview", "Übersicht"},
	CtlGroupSettings:          {"Global settings", "Globale Einstellungen"},
	CtlGroupKeys:              {"API keys", "API-Schlüssel"},
	CtlGroupStreams:           {"Streams", "Streams"},
	CtlGroupDJs:               {"DJ accounts", "DJ-Konten"},
	CtlGroupLocations:         {"Storage locations for music", "Speicherorte für Musik"},
	CtlGroupImports:           {"Import folders", "Import-Ordner"},
	CtlGroupTLS:               {"Certificate", "Zertifikat"},
	CtlGroupGeoIP:             {"Countries of listeners (GeoLite2)", "Länder der Hörer (GeoLite2)"},
	CtlGroupBackup:            {"Backup", "Backup"},
	CtlGroupAPI:               {"Any call of the API", "Beliebiger Aufruf der API"},
	CtlGroupVersion:           {"Version of this program", "Version dieses Programms"},
	CtlError:                  {"Error: %s", "Fehler: %s"},
	CtlUsageError:             {"Wrong use: %s\nUsage: tonveil %s", "Falscher Aufruf: %s\nAufruf: tonveil %s"},
	CtlArgumentCount:          {"wrong number of arguments", "falsche Zahl von Argumenten"},
	CtlUnknownCommand:         {"Unknown command %q; see: tonveil help", "Unbekannter Befehl %q; siehe: tonveil help"},
	CtlNoServer:               {"No server: run \"tonveil login\" or set TONVEIL_URL", "Kein Server: führe \"tonveil login\" aus oder setze TONVEIL_URL"},
	CtlNoKey:                  {"No API key for %s: run \"tonveil login\" or set TONVEIL_API_KEY", "Kein API-Schlüssel für %s: führe \"tonveil login\" aus oder setze TONVEIL_API_KEY"},
	CtlNotHTTPS:               {"The address of the server must be an https:// one", "Die Adresse des Servers muss eine https://-Adresse sein"},
	CtlCertificate:            {"The server at %s presents the certificate %s", "Der Server unter %s zeigt das Zertifikat %s"},
	CtlCertificateAsk:         {"Compare it with the server log. Is it right? [y/N] ", "Vergleiche es mit dem Server-Log. Stimmt es? [y/N] "},
	CtlCertificateChanged:     {"The certificate of the server is %s, not the expected one. Compare with the server log; if it is right, run \"tonveil login\" again", "Das Zertifikat des Servers ist %s, nicht das erwartete. Vergleiche mit dem Server-Log; stimmt es, führe \"tonveil login\" erneut aus"},
	CtlCertificateUnconfirmed: {"The certificate was not confirmed", "Das Zertifikat wurde nicht bestätigt"},
	CtlCertificateRemembered:  {"The new certificate is remembered for this login", "Das neue Zertifikat ist für diese Anmeldung gemerkt"},
	CtlNewFingerprint:         {"Where the fingerprint is given by option or TONVEIL_FINGERPRINT, change it to %s", "Wo der Fingerabdruck als Option oder in TONVEIL_FINGERPRINT steht, ändere ihn auf %s"},
	CtlNoConfig:               {"There is no place to store the login; give a file with --config", "Es gibt keinen Ort für die Anmeldedaten; gib eine Datei mit --config an"},
	CtlAskURL:                 {"Server address [%s]: ", "Server-Adresse [%s]: "},
	CtlAskKey:                 {"API key: ", "API-Schlüssel: "},
	CtlAskAdminKey:            {"API key (at first the ADMIN_API_KEY from .env): ", "API-Schlüssel (anfangs der ADMIN_API_KEY aus .env): "},
	CtlLoggedIn:               {"Logged in to %s as %s (%s); stored in %s", "An %s angemeldet als %s (%s); gespeichert in %s"},
	CtlLoggedOut:              {"Logged out", "Abgemeldet"},
	CtlKeyRejected:            {"The server does not accept this key. ADMIN_API_KEY only works until there is an admin key; \"server reset-admin\" makes a new one", "Der Server nimmt diesen Schlüssel nicht an. ADMIN_API_KEY gilt nur, bis es einen Admin-Schlüssel gibt; \"server reset-admin\" erzeugt einen neuen"},
	CtlNotConfirmed:           {"Not done; confirm it or use --yes", "Nicht ausgeführt; bestätige oder nimm --yes"},
	CtlConfirmDelete:          {"Delete %q? This cannot be undone. [y/N] ", "%q löschen? Das lässt sich nicht rückgängig machen. [y/N] "},
	CtlConfirmRevoke:          {"Revoke the key %q? [y/N] ", "Den Schlüssel %q sperren? [y/N] "},
	CtlNotFound:               {"Nothing is called %q", "Nichts heißt %q"},
	CtlAmbiguous:              {"Several are called %q; use the ID", "Mehrere heißen %q; nimm die ID"},
	CtlDone:                   {"Done", "Erledigt"},
	CtlNothing:                {"Nothing to change", "Nichts zu ändern"},
	CtlUnreadable:             {"The answer of the server cannot be read", "Die Antwort des Servers ist nicht lesbar"},
	CtlSecretArgument:         {"%s is not given on the command line, where others could see it; it is asked for or read from a file", "%s wird nicht auf der Kommandozeile angegeben, wo andere es sehen könnten; es wird abgefragt oder aus einer Datei gelesen"},
	CtlSecretData:             {"Data with a secret is not given on the command line; use --data @file or --data -", "Daten mit einem Geheimnis werden nicht auf der Kommandozeile angegeben; nimm --data @Datei oder --data -"},
	CtlNotJSON:                {"The data is not valid JSON", "Die Daten sind kein gültiges JSON"},
	CtlNewPassword:            {"New password: ", "Neues Passwort: "},
	CtlRepeat:                 {"Repeat: ", "Wiederholen: "},
	CtlMismatch:               {"The two differ", "Die beiden Eingaben unterscheiden sich"},
	CtlShownOnce:              {"The secret is shown only this once.", "Das Geheimnis wird nur dieses eine Mal angezeigt."},
	CtlLicenseKey:             {"MaxMind license key: ", "MaxMind-Lizenzschlüssel: "},
	CtlTLSFiles:               {"give both --cert and --key", "gib --cert und --key an"},
	CtlEmergencyKey:           {"EMERGENCY KEY, shown only this once. It opens the backup if the passphrase is lost. Keep it safe, away from the server:", "NOTFALLSCHLÜSSEL, nur dieses eine Mal angezeigt. Er öffnet das Backup, wenn das Passwort verloren ist. Bewahre ihn sicher auf, getrennt vom Server:"},
	CtlPassphrase:             {"New backup passphrase: ", "Neues Backup-Passwort: "},
	CtlOldPassphrase:          {"Current backup passphrase: ", "Bisheriges Backup-Passwort: "},
	CtlSFTPPassword:           {"Password of %s: ", "Passwort von %s: "},
	CtlHostKey:                {"The SFTP server presents the host key %s (%s). Is that right? [y/N] ", "Der SFTP-Server zeigt den Host-Schlüssel %s (%s). Stimmt das? [y/N] "},
	CtlHostKeyNeeded:          {"The host key is not confirmed; the server presents %s (%s). If that is right, give it with --host-key", "Der Host-Schlüssel ist nicht bestätigt; der Server zeigt %s (%s). Wenn das stimmt, gib ihn mit --host-key an"},
	CtlTestOwner:              {"The target can be written; it belongs to: %s", "Das Ziel ist beschreibbar; es gehört: %s"},
	CtlBackupStarted:          {"Backup started", "Backup gestartet"},
	CtlBackupResult:           {"Backup finished: %s %s", "Backup fertig: %s %s"},
	CtlBackupFailed:           {"The backup failed: %s", "Das Backup ist fehlgeschlagen: %s"},
	CtlStatusServer:           {"Server %s: %s", "Server %s: %s"},
	CtlStatusKey:              {"Key %s (%s)", "Schlüssel %s (%s)"},
	CtlStatusBackupOff:        {"Backup: not configured", "Backup: nicht eingerichtet"},
	CtlStatusBackup:           {"Backup: last run %s at %s; next at %s", "Backup: letzter Lauf %s um %s; nächster um %s"},
	CtlSetupAdmin:             {"An admin key was made; ADMIN_API_KEY no longer works.", "Ein Admin-Schlüssel wurde erzeugt; ADMIN_API_KEY gilt nicht mehr."},
	CtlSetupKeyLost:           {"If an admin key was made but did not arrive, make a new one with \"server reset-admin\"", "Falls ein Admin-Schlüssel erzeugt wurde, aber nicht ankam, erzeuge mit \"server reset-admin\" einen neuen"},
	CtlSetupStored:            {"It is stored in %s.", "Er ist in %s gespeichert."},
	CtlSetupKeyNotStored:      {"The key could NOT be stored (%s). Write it down now.", "Der Schlüssel konnte NICHT gespeichert werden (%s). Schreib ihn jetzt auf."},
	CtlSetupSecret:            {"Admin key, shown only this once: %s", "Admin-Schlüssel, nur dieses eine Mal angezeigt: %s"},
	CtlSetupExists:            {"Already there: %s", "Schon vorhanden: %s"},
	CtlSetupLocation:          {"Folder for music below the media directory; it must exist and be empty (- to skip) [music]: ", "Ordner für Musik unterhalb des Medien-Ordners; er muss existieren und leer sein (- zum Überspringen) [music]: "},
	CtlSetupStream:            {"Name of the first stream (- to skip) [My Radio]: ", "Name des ersten Streams (- zum Überspringen) [My Radio]: "},
	CtlSetupDJ:                {"User name of a first DJ (empty to skip): ", "Benutzername eines ersten DJs (leer zum Überspringen): "},
	CtlSetupStarted:           {"Stream %q is running: listeners on port %v, DJs on port %v", "Stream %q läuft: Hörer auf Port %v, DJs auf Port %v"},
	CtlSetupDone:              {"Done. Next: upload music and set up the backup with \"tonveil backup set\".", "Fertig. Als Nächstes: Musik hochladen und mit \"tonveil backup set\" das Backup einrichten."},

	ErrBackupNotConfigured:      {"No backup is configured", "Es ist kein Backup eingerichtet"},
	ErrBackupRunning:            {"A backup is running; try again later", "Ein Backup läuft; bitte später erneut versuchen"},
	ErrBackupTarget:             {"The backup target cannot be used: %s", "Das Backup-Ziel kann nicht benutzt werden: %s"},
	ErrBackupNotWritable:        {"The server (user %d) cannot write to %s; give it the directory, e.g. with chown", "Der Server (Benutzer %d) kann nicht in %s schreiben; gib ihm den Ordner, z. B. mit chown"},
	ErrBackupNoMarker:           {"The target holds no backup of this server; is it mounted?", "Im Ziel liegt kein Backup dieses Servers; ist es eingehängt?"},
	ErrBackupForeign:            {"The target belongs to another installation; set adopt to take it over", "Das Ziel gehört einer anderen Installation; mit adopt wird es übernommen"},
	ErrBackupOverlap:            {"The backup directory overlaps with the storage location or import folder %q", "Der Backup-Ordner überschneidet sich mit dem Speicherort oder Import-Ordner %q"},
	ErrBackupPath:               {"The path must be a relative one without \"..\"", "Der Pfad muss relativ sein und ohne \"..\""},
	ErrBackupPassphrase:         {"Encryption needs a passphrase of at least %d characters", "Die Verschlüsselung braucht ein Passwort mit mindestens %d Zeichen"},
	ErrBackupOldPassphrase:      {"Changing the passphrase needs the old one or the emergency key", "Zum Ändern des Passworts braucht es das alte oder den Notfallschlüssel"},
	ErrBackupWrongPassphrase:    {"Wrong passphrase or emergency key", "Falsches Passwort oder falscher Notfallschlüssel"},
	ErrBackupSettings:           {"Invalid backup setting: %s", "Ungültige Backup-Einstellung: %s"},
	ErrBackupNoSnapshot:         {"No complete snapshot found", "Kein vollständiger Stand gefunden"},
	ErrBackupDamaged:            {"%s is damaged", "%s ist beschädigt"},
	ErrBackupDamagedFiles:       {"%d files are damaged or missing", "%d Dateien sind beschädigt oder fehlen"},
	ErrBackupUnencrypted:        {"Snapshot %s is not encrypted, so anyone who can write to the backup target could have put it there. See -list whether you expect it. Take an older one with -snapshot, or use this one anyway with -unencrypted", "Der Stand %s ist nicht verschlüsselt, ihn kann also jeder dort abgelegt haben, der auf das Backup-Ziel schreiben darf. Prüfe mit -list, ob du ihn erwartest. Nimm mit -snapshot einen älteren oder diesen trotzdem mit -unencrypted"},
	ErrBackupRenamed:            {"The name of snapshot %s does not fit the time it was made (%s); its folder was renamed or copied. Give it its old name, or choose another one with -snapshot", "Der Name des Standes %s passt nicht zu seinem Zeitpunkt (%s); der Ordner wurde umbenannt oder kopiert. Gib ihm den alten Namen oder wähle mit -snapshot einen anderen"},
	ErrBackupNewer:              {"The snapshot is of a newer version (schema %d, this program knows %d)", "Der Stand stammt von einer neueren Version (Schema %d, dieses Programm kennt %d)"},
	ErrBackupServerRunning:      {"The database is in use; stop the server first", "Die Datenbank ist in Benutzung; stoppe zuerst den Server"},
	ErrBackupNotEmpty:           {"The database is not empty; use -force to replace it (it is kept under another name)", "Die Datenbank ist nicht leer; mit -force wird sie ersetzt (sie bleibt unter anderem Namen erhalten)"},
	ErrBackupInterrupted:        {"The backup was interrupted", "Das Backup wurde unterbrochen"},
	ErrBackupLogin:              {"An SFTP target needs a password or a private key", "Ein SFTP-Ziel braucht ein Passwort oder einen privaten Schlüssel"},
	ErrBackupHostKeyChanged:     {"The server presents the host key %s (%s), not the confirmed %s", "Der Server zeigt den Host-Schlüssel %s (%s), nicht den bestätigten %s"},
	ErrBackupHostKeyUnconfirmed: {"The server's host key is not confirmed; it presents %s (%s). If that is right, set it as the host key", "Der Host-Schlüssel des Servers ist nicht bestätigt; er zeigt %s (%s). Wenn das stimmt, trage ihn als Host-Schlüssel ein"},
	CLIRestorePassword:          {"Password for %s: ", "Passwort für %s: "},
	CLIRestoreHostKey:           {"The server %s presents the host key %s (%s). Is that right? [y/N] ", "Der Server %s zeigt den Host-Schlüssel %s (%s). Stimmt das? [y/N] "},
	LogBackupDone:               {"backup finished", "Backup fertig"},
	LogBackupFailed:             {"backup failed", "Backup fehlgeschlagen"},
	BackupUnreadable:            {"The file of title %s (%s) cannot be read and is not in the backup", "Die Datei des Titels %s (%s) kann nicht gelesen werden und fehlt im Backup"},
	BackupDiffers:               {"The file of title %s (%s) differs from the one in the library; it was copied as it is", "Die Datei des Titels %s (%s) weicht von der in der Bibliothek ab; sie wurde so kopiert, wie sie ist"},
	BackupPruneFailed:           {"Old snapshots were not removed: %s", "Alte Stände wurden nicht gelöscht: %s"},
	BackupPruneKept:             {"Old snapshots were kept: they hold the only copy of a file that cannot be read now", "Alte Stände bleiben: Sie enthalten die einzige Kopie einer Datei, die gerade nicht lesbar ist"},
	BackupLocationGone:          {"A selected storage location no longer exists: %s", "Ein ausgewählter Speicherort existiert nicht mehr: %s"},
	CLISnapshot:                 {"%s  %d audio files, encrypted: %t", "%s  %d Audiodateien, verschlüsselt: %t"},
	CLIRestoreSnapshot:          {"Snapshot %s of %s", "Stand %s vom %s"},
	CLIRestorePassphrase:        {"Backup passphrase: ", "Backup-Passwort: "},
	CLIRestoreDatabase:          {"Restoring the database ...", "Datenbank wird eingespielt ..."},
	CLIRestoreFiles:             {"Restoring the audio files ...", "Audiodateien werden zurückgeholt ..."},
	CLIRestoreAsk:               {"The storage location %q has no marker at %s. Create it there? [y/N] ", "Der Speicherort %q hat unter %s keine Markierung. Dort anlegen? [y/N] "},
	CLIRestoreNoLocation:        {"Storage location %q cannot be used: %s", "Speicherort %q kann nicht benutzt werden: %s"},
	CLIRestoreCounts:            {"Titles: %d files kept, %d restored, %d missing", "Titel: %d Dateien behalten, %d zurückgeholt, %d fehlen"},
	CLIRestoreOld:               {"The previous database is kept as %s; remove it with: DROP DATABASE %s;", "Die bisherige Datenbank bleibt als %s; entfernen mit: DROP DATABASE %s;"},
	CLIRestoreDone:              {"Done. The backup schedule is off, and this server counts as a new installation: configure the backup with adopt to use the target again.", "Fertig. Der Backup-Zeitplan ist aus, und dieser Server gilt als neue Installation: Richte das Backup mit adopt ein, um das Ziel wieder zu benutzen."},
	CLIVerifyDamaged:            {"Damaged: %s", "Beschädigt: %s"},
	CLIVerifyDone:               {"Read the database and %d audio files; %d titles have no file in this snapshot", "Datenbank und %d Audiodateien gelesen; %d Titel haben in diesem Stand keine Datei"},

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
	ErrNoLocationConfigured: {"No storage location is configured", "Es ist kein Speicherort eingerichtet"},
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
	ErrUnknownReference:     {"Unknown entry in %q", "Unbekannter Eintrag in %q"},
	ErrItemsOneOf:           {"Give either media_ids or item_ids", "Entweder media_ids oder item_ids angeben"},
	ErrPlaylistChanged:      {"The playlist has been changed in the meantime", "Die Playlist wurde inzwischen geändert"},
	ErrDefaultCategory:      {"The default category cannot be deleted", "Die Standard-Kategorie kann nicht gelöscht werden"},
	ErrDefaultPlaylist:      {"The default playlist cannot be deleted, stays shared and keeps the default category", "Die Standard-Playlist kann nicht gelöscht werden, bleibt gemeinsam und behält die Standard-Kategorie"},
	ErrTimes:                {"start_time and end_time belong together and differ", "start_time und end_time gehören zusammen und sind verschieden"},
	ErrDateRange:            {"to_date must not be before from_date", "to_date darf nicht vor from_date liegen"},
	ErrInsertRule:           {"Set exactly one of every_minutes, every_songs and at_minutes", "Genau eines von every_minutes, every_songs und at_minutes angeben"},
	ErrTooManyRules:         {"A stream can have %d of them at most", "Ein Stream kann davon höchstens %d haben"},
	ErrNotPlaying:           {"The AutoDJ is not playing a title on this stream", "Der AutoDJ spielt auf diesem Stream gerade keinen Titel"},
	ErrNotWaiting:           {"No DJ is waiting on this stream", "Auf diesem Stream wartet kein DJ"},
	ErrChanged: {"Something else is on this stream than expected",
		"Auf diesem Stream ist inzwischen etwas anderes als erwartet"},

	LogLibraryFailed: {"library operation failed", "Vorgang in der Bibliothek fehlgeschlagen"},
	LogMediaFailed:   {"title cannot be used", "Titel kann nicht verwendet werden"},
	LogAutoDJFailed:  {"AutoDJ problem", "Problem im AutoDJ"},
	LogReplacedLeft:  {"the replaced file could not be deleted", "die ersetzte Datei konnte nicht gelöscht werden"},
	LogTotalsFailed: {"the number and length of playlists could not be computed",
		"Anzahl und Länge der Playlists konnten nicht berechnet werden"},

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
	ListenerBadRequest:  {"This stream does not offer this format or bitrate (mp3, aac or opus with 64, 96, 128, 192, 256 or 320)", "Dieser Stream bietet dieses Format oder diese Bitrate nicht an (mp3, aac oder opus mit 64, 96, 128, 192, 256 oder 320)"},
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
	LogVersion:       {"Version of the server", "Version des Servers"},
	LogStopping:      {"Shutting down", "Wird beendet"},
	LogSuperuser:     {"The database user is a superuser: whoever gets into the database can then run programs on its server. Use a role without that right, as docker-compose.yml does", "Der Datenbankbenutzer ist Superuser: Wer in die Datenbank gelangt, kann damit Programme auf ihrem Server ausführen. Nimm eine Rolle ohne dieses Recht, wie es docker-compose.yml tut"},
	LogNoAdmin:       {"No admin key available: set ADMIN_API_KEY or run 'server reset-admin'", "Kein Admin-Schlüssel vorhanden: ADMIN_API_KEY setzen oder 'server reset-admin' ausführen"},
	LogSelfSigned:    {"Created a self-signed certificate", "Selbstsigniertes Zertifikat erzeugt"},
	LogCertificate:   {"Server certificate", "Zertifikat des Servers"},
	LogRequest:       {"Request", "Anfrage"},
	LogRequestFailed: {"Request failed", "Anfrage fehlgeschlagen"},
	LogAuditFailed:   {"Action was carried out but not recorded in the change log", "Aktion wurde ausgeführt, aber nicht im Änderungsprotokoll erfasst"},
	LogFailed:        {"Stopped with an error", "Mit Fehler beendet"},

	CLIUsage: {
		"Usage: server <command> [options]\n\nCommands:\n  serve        start the server\n  reset-admin  create a new admin key\n  restore      bring a backup back (server stopped)\n\nOptions of restore:\n  -from DIR    backup target, below the backup directory or absolute,\n               or sftp://user@host[:port]/path (/~/path: login directory)\n  -host-key F, -password-file F, -key-file F   for SFTP\n  -list        show the snapshots\n  -verify      read everything, change nothing\n  -snapshot N  which snapshot (default: newest)\n  -force       replace a database that is not empty\n  -yes         do not ask before creating storage locations\n  -unencrypted accept a snapshot that is not encrypted\n  -passphrase-file F, -emergency-key-file F\n\nOptions:\n  -lang en|de  system language (default: TONVEIL_LANG or en)\n  -bind ADDR   serve: address to listen on (default: all)",
		"Aufruf: server <Befehl> [Optionen]\n\nBefehle:\n  serve        Server starten\n  reset-admin  neuen Admin-Schlüssel erzeugen\n  restore      ein Backup zurückspielen (Server gestoppt)\n\nOptionen von restore:\n  -from ORDNER Backup-Ziel, unterhalb des Backup-Ordners oder absolut,\n               oder sftp://user@host[:port]/pfad (/~/pfad: Login-Ordner)\n  -host-key F, -password-file D, -key-file D   für SFTP\n  -list        Stände anzeigen\n  -verify      alles lesen, nichts ändern\n  -snapshot N  welcher Stand (Standard: der neueste)\n  -force       eine nicht leere Datenbank ersetzen\n  -yes         vor dem Anlegen von Speicherorten nicht fragen\n  -unencrypted einen unverschlüsselten Stand annehmen\n  -passphrase-file F, -emergency-key-file F\n\nOptionen:\n  -lang en|de  Systemsprache (Standard: TONVEIL_LANG oder en)\n  -bind ADR    serve: Adresse zum Lauschen (Standard: alle)",
	},
	CLIAdminCreated:  {"New admin key (shown only once):", "Neuer Admin-Schlüssel (wird nur einmal angezeigt):"},
	CfgInvalidPort:   {"%s: invalid port %q", "%s: ungültiger Port %q"},
	CfgDBPassword:    {"DB_PASSWORD is missing", "DB_PASSWORD fehlt"},
	CfgAdminKeyShort: {"ADMIN_API_KEY needs at least %d characters", "ADMIN_API_KEY braucht mindestens %d Zeichen"},
	CfgLanguage:      {"unsupported language %q, use en or de", "nicht unterstützte Sprache %q, möglich sind en und de"},
}
