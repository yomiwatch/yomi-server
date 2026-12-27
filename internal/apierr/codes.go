package apierr

// Error codes in the "code" field of API errors. They are stable: the TV
// app and the admin UI translate them, so never change or reuse a value;
// add a new code instead. docs/api.md lists every code with its HTTP status.
const (
	// --- shared by both APIs ---

	// CodeNotFound (404): unknown route or malformed id in the path.
	CodeNotFound = "not_found"
	// CodeInternal (500): unexpected server error (details are in the log).
	CodeInternal = "internal_error"
	// CodeInvalidJSON (400): the request body is not valid JSON.
	CodeInvalidJSON = "invalid_json"
	// CodeRateLimited (429): too many attempts (from this address, for this username or by this user); try again later.
	CodeRateLimited = "rate_limited"
	// CodeJSONRequired (415): a changing request without Content-Type: application/json (admin API; TV API requests signed in with the user cookie).
	CodeJSONRequired = "json_required"
	// CodeInvalidCredentials (401): incorrect username or password (also the current password on a change).
	CodeInvalidCredentials = "invalid_credentials"
	// CodeInvalidUsername (400): a username has 2 to 32 characters a-z, 0-9, ".", "_" or "-".
	CodeInvalidUsername = "invalid_username"
	// CodeUsernameTaken (409): another user already has this username.
	CodeUsernameTaken = "username_taken"
	// CodePasswordTooShort (400): a password has fewer than 10 characters.
	CodePasswordTooShort = "password_too_short"
	// CodePasswordTooLong (400): a password is longer than 1024 bytes.
	CodePasswordTooLong = "password_too_long"

	// --- TV API: pairing, profiles ---

	// CodeUnauthorized (401): no or invalid device/session token.
	CodeUnauthorized = "unauthorized"
	// CodeInvalidPairingCode (400): pairing code unknown, not approved, expired or used.
	CodeInvalidPairingCode = "invalid_pairing_code"
	// CodeInvalidSecretHash (400): secretHash is not base64url (no padding) of a SHA-256 hash.
	CodeInvalidSecretHash = "invalid_secret_hash"
	// CodeProfileNotFound (404): the profile does not exist.
	CodeProfileNotFound = "profile_not_found"
	// CodeWrongPIN (403): PIN missing or incorrect.
	CodeWrongPIN = "wrong_pin"
	// CodeTooManyPINAttempts (429): 5 wrong PINs on this device (a browser:
	// by its user) within a minute, or the profile is locked after repeated
	// wrong PINs.
	CodeTooManyPINAttempts = "too_many_pin_attempts"
	// CodeProfileLocked (403): the device is locked to another profile.
	CodeProfileLocked = "profile_locked"
	// CodeInternetOff (403): internet access is off (no address chosen yet, or Yomi Connect without an internet port), so the server only answers local addresses (home network, VPN); this client is outside (public, or unknown behind a proxy that is not trusted).
	CodeInternetOff = "internet_off"
	// CodeHTTPSRequired (403): a plain-http request from outside the home network (a router forward straight to the port); only https is served there, so passwords never cross the internet in the clear. In custom-URL mode a request on the custom URL's host is exempt: the user's proxy terminated TLS.
	CodeHTTPSRequired = "https_required"
	// CodeOriginMismatch (403): a change (a method other than GET, HEAD or OPTIONS) on the admin API or the web API, or with a user cookie, whose Origin header is missing or is not the request's own origin: a page of another site, or of another port or service on the same name, sent it.
	CodeOriginMismatch = "origin_mismatch"

	// --- TV API: catalogue ---

	// CodeItemNotFound (404): the item does not exist (or has no playable file).
	CodeItemNotFound = "item_not_found"
	// CodeInvalidQuery (400): invalid kind, filter, sort, q or year (admin item list: bad kind, sort or library; TMDB search), or the nonce of GET /api/v1/connect-proof.
	CodeInvalidQuery = "invalid_query"
	// CodeInvalidPaging (400): offset or limit is not a non-negative number.
	CodeInvalidPaging = "invalid_paging"
	// CodeInvalidProgress (400): position or duration is invalid.
	CodeInvalidProgress = "invalid_progress"
	// CodeNotPlayable (400): progress for, or syncing the subtitles of, an item that is not a movie or episode.
	CodeNotPlayable = "not_playable"
	// CodeNotFavoritable (400): only movies and series can be favourites.
	CodeNotFavoritable = "not_favoritable"
	// CodeImageNotFound (404): unknown image key.
	CodeImageNotFound = "image_not_found"
	// CodeTrailerUnavailable (404): the movie or series has no trailer that can be played (no trailer file, and no YouTube trailer or YouTube does not give it).
	CodeTrailerUnavailable = "trailer_unavailable"

	// --- TV API: playback ---

	// CodeInvalidStartPosition (400): startSeconds is negative or not a number.
	CodeInvalidStartPosition = "invalid_start_position"
	// CodeInvalidTrackIndex (400): audioIndex or subtitleIndex is not a whole number or null (subtitleIndex may also be -1).
	CodeInvalidTrackIndex = "invalid_track_index"
	// CodeAgeRestricted (403): the title is above the profile's age limit (or has no rating).
	CodeAgeRestricted = "age_restricted"
	// CodeFileUnreadable (409): the item's file could not be read properly by ffprobe.
	CodeFileUnreadable = "file_unreadable"
	// CodeTranscoderBusy (503): too many concurrent video transcodes.
	CodeTranscoderBusy = "transcoder_busy"
	// CodeTranscodeDirFull (507): not enough free space in the transcode folder.
	CodeTranscodeDirFull = "transcode_dir_full"
	// CodeFFmpegFailed (502): ffmpeg exited with an error for this file.
	CodeFFmpegFailed = "ffmpeg_failed"
	// CodeTranscodingOff (409): the file can only be played by converting the
	// video, and video transcoding is switched off in the settings.
	CodeTranscodingOff = "transcoding_off"
	// CodeStreamNotReady (502): ffmpeg did not produce a playlist in time.
	CodeStreamNotReady = "stream_not_ready"
	// CodeSessionNotFound (404): unknown playback session (or not yours).
	CodeSessionNotFound = "session_not_found"
	// CodeSessionStopped (404): the playback session has been stopped or reaped.
	CodeSessionStopped = "session_stopped"
	// CodeInvalidStage (400): stage is not "video" or "audio".
	CodeInvalidStage = "invalid_stage"
	// CodeNoHeavierStep (409): nothing left to fall back to for this failure.
	CodeNoHeavierStep = "no_heavier_step"
	// CodeStreamFileNotFound (404): not a playlist or segment name of this session.
	CodeStreamFileNotFound = "stream_file_not_found"
	// CodeStreamFileNotReady (404): the segment does not exist (yet).
	CodeStreamFileNotReady = "stream_file_not_ready"
	// CodeSubtitleNotFound (404): unknown file or subtitle track, or (rejecting) an unknown subtitle id.
	CodeSubtitleNotFound = "subtitle_not_found"
	// CodeSubtitleIsImage (404): the track is an image subtitle (burn-in only, no WebVTT).
	CodeSubtitleIsImage = "subtitle_is_image"
	// CodeSubtitleConversionFailed (502): converting the track to WebVTT failed.
	CodeSubtitleConversionFailed = "subtitle_conversion_failed"

	// --- TV API: users (web) ---

	// CodeUserUnauthorized (401): no, or an invalid or expired, user cookie.
	CodeUserUnauthorized = "user_unauthorized"
	// CodeInvitationInvalid (410): the invitation is unknown, used, revoked or expired.
	CodeInvitationInvalid = "invitation_invalid"
	// CodePasswordLinkInvalid (410): the password link is unknown, used or expired.
	CodePasswordLinkInvalid = "password_link_invalid"
	// CodeWrongAddress (403): the web app, the web API, the admin screen or the admin API on the Yomi Connect LAN name, which is for the TVs only.
	CodeWrongAddress = "wrong_address"
	// CodePasswordChangeRequired (403): the user must change the temporary password first (web API, admin API and the TV API with the user cookie).
	CodePasswordChangeRequired = "password_change_required"

	// --- web API: account and household ---

	// CodeNotHouseholdManager (403): the user may not manage the household.
	CodeNotHouseholdManager = "not_household_manager"
	// CodeUserIsManager (403): the target user may manage the household; only the server admin changes them.
	CodeUserIsManager = "user_is_manager"
	// CodeUserIsAdmin (403): the target user is a server administrator; household managers cannot change them.
	CodeUserIsAdmin = "user_is_admin"
	// CodePasswordUnchanged (400): the new password equals the current one (so a forced change cannot keep a temporary password).
	CodePasswordUnchanged = "password_unchanged"
	// CodePasswordConfirmationRequired (403): confirm the own password first (POST /web/me/confirm-password).
	CodePasswordConfirmationRequired = "password_confirmation_required"
	// CodeDeviceNotFound (404): the device does not exist (for a user: or is not one they may handle).
	CodeDeviceNotFound = "device_not_found"
	// CodeProfileNameRequired (400): name missing when creating a profile.
	CodeProfileNameRequired = "profile_name_required"
	// CodeInvalidProfileName (400): name must be 1 to 64 characters.
	CodeInvalidProfileName = "invalid_profile_name"
	// CodeInvalidColor (400): colour must be one of the eight colour keys.
	CodeInvalidColor = "invalid_color"
	// CodeInvalidMaxAge (400): maxAge must be an age of GET /rating-systems (not 0 or 18) or null.
	CodeInvalidMaxAge = "invalid_max_age"
	// CodeInvalidAudioLanguage (400): audioLanguage must be a known 2-letter language code, or "" for the original audio; track-choice also accepts a known 3-letter code (nld) and stores it as ISO 639-1.
	CodeInvalidAudioLanguage = "invalid_audio_language"
	// CodeInvalidSubtitleMode (400): subtitleMode must be off, always or foreign.
	CodeInvalidSubtitleMode = "invalid_subtitle_mode"
	// CodeInvalidSubtitleLanguage (400): subtitleLanguage must be a known 2-letter language code, and is required when subtitleMode is not off; track-choice also accepts a known 3-letter code (nld) and stores it as ISO 639-1 ("" = no subtitles there).
	CodeInvalidSubtitleLanguage = "invalid_subtitle_language"
	// CodeInvalidPIN (400): a PIN must be exactly 4 digits.
	CodeInvalidPIN = "invalid_pin"
	// CodeInvitationNotFound (404): the invitation does not exist, or is already used, revoked or expired.
	CodeInvitationNotFound = "invitation_not_found"
	// CodeInvalidBinding (400): the household, profile and canManage do not go together (a profile of another household, or canManage with a profile; a new household needs a name and no profile).
	CodeInvalidBinding = "invalid_binding"
	// CodeAddressNotSet (409): no address is chosen yet, so there is no link to give out; choose one in the settings first.
	CodeAddressNotSet = "address_not_set"
	// Pairing a TV (POST /web/devices/claim; also the admin API's POST /devices/claim):
	// CodePairingCodeUnknown (404): pairing code unknown (locally and at Yomi Connect).
	CodePairingCodeUnknown = "pairing_code_unknown"
	// CodePairingCodeExpired (404): pairing code expired at Yomi Connect.
	CodePairingCodeExpired = "pairing_code_expired"
	// CodePairingCodeUsed (409): pairing code already used.
	CodePairingCodeUsed = "pairing_code_used"
	// CodeTVAppTooOld (409): the TV app is too old to pair through Yomi Connect safely.
	CodeTVAppTooOld = "tv_app_too_old"
	// CodeConnectNotRegistered (503): the server is not registered with Yomi Connect yet.
	CodeConnectNotRegistered = "connect_not_registered"
	// CodeConnectNoAddress (503): the server has no address at Yomi Connect yet.
	CodeConnectNoAddress = "connect_no_address"
	// CodeConnectUnreachable (502): Yomi Connect is unreachable or failed.
	CodeConnectUnreachable = "connect_unreachable"

	// --- admin API: access ---

	// CodeHostNotAllowed (403): unknown Host for a browser request: the admin screen, the web app, the web API or a request with the user cookie (DNS rebinding protection).
	CodeHostNotAllowed = "host_not_allowed"
	// CodeAdminLANOnly (403): the admin screen only answers local addresses (home network, VPN); this client's address is public, or unknown (forwarded by a proxy that is not trusted, or by a trusted one without X-Forwarded-For).
	CodeAdminLANOnly = "admin_lan_only"
	// CodeAdminUnauthorized (401): not signed in (no valid user session on the admin API).
	CodeAdminUnauthorized = "admin_unauthorized"
	// CodeAdminRequired (403): signed in, but the user does not have the server administrator right.
	CodeAdminRequired = "admin_required"
	// CodeAlreadySetUp (409): the first administrator has already been created.
	CodeAlreadySetUp = "already_set_up"

	// --- admin API: server administrators ---

	// CodeCannotDeleteSelf (409): you cannot delete your own account.
	CodeCannotDeleteSelf = "cannot_delete_self"
	// CodeCannotChangeOwnAdmin (409): nobody can grant or revoke their own server administrator right.
	CodeCannotChangeOwnAdmin = "cannot_change_own_admin"
	// CodeLastAdmin (409): the last server administrator cannot be deleted or lose the right.
	CodeLastAdmin = "last_admin"

	// --- admin API: libraries and matching ---

	// CodeInvalidLibraryKind (400): kind is not "movies" or "series".
	CodeInvalidLibraryKind = "invalid_library_kind"
	// CodePathNotAbsolute (400): the library path is empty or not absolute.
	CodePathNotAbsolute = "path_not_absolute"
	// CodePathOutsideMedia (400): the library path is not inside the media folder.
	CodePathOutsideMedia = "path_outside_media"
	// CodePathNotFolder (400): the library path does not exist or is not a folder.
	CodePathNotFolder = "path_not_folder"
	// CodeFolderNotFound (404): the folder to browse does not exist.
	CodeFolderNotFound = "folder_not_found"
	// CodeFolderNotReadable (403): the folder to browse cannot be read.
	CodeFolderNotReadable = "folder_not_readable"
	// CodePathOverlaps (400): the library path is inside or around another library.
	CodePathOverlaps = "path_overlaps_library"
	// CodeLibraryExists (409): this folder already is a library.
	CodeLibraryExists = "library_exists"
	// CodeLibraryNotFound (404): the library does not exist.
	CodeLibraryNotFound = "library_not_found"
	// CodeLibraryScanning (409): the library is being scanned right now.
	CodeLibraryScanning = "library_scanning"
	// CodeScanUnavailable (503): scanning is not available.
	CodeScanUnavailable = "scan_unavailable"
	// CodeScanNotRunning (409): stopping a scan while the library is not being scanned.
	CodeScanNotRunning = "scan_not_running"
	// CodeScanBusy (409): a title scan or a hand-set episode number while a library is being scanned.
	CodeScanBusy = "scan_busy"
	// CodeTitleScanFailed (500): a title's folders could not be scanned (unreadable, or the library looks unmounted).
	CodeTitleScanFailed = "title_scan_failed"
	// CodeInvalidEpisodeNumber (400): season or episode missing or out of range when setting an episode's number.
	CodeInvalidEpisodeNumber = "invalid_episode_number"
	// CodeInvalidTMDBID (400): tmdbId is not a positive number.
	CodeInvalidTMDBID = "invalid_tmdb_id"
	// CodeTMDBUnavailable (503): TMDB matching is not available.
	CodeTMDBUnavailable = "tmdb_unavailable"
	// CodeTMDBNoKey (503): no TMDB key is configured.
	CodeTMDBNoKey = "tmdb_no_key"
	// CodeTMDBIDNotFound (404): this id does not exist at TMDB.
	CodeTMDBIDNotFound = "tmdb_id_not_found"
	// CodeTMDBFailed (502): matching failed; TMDB may be unreachable.
	CodeTMDBFailed = "tmdb_failed"
	// CodeInvalidRating (400): rating must be an age of GET /rating-systems or null.
	CodeInvalidRating = "invalid_rating"
	// CodeNotRateable (400): only movies and series have a rating (seasons and episodes inherit it).
	CodeNotRateable = "not_rateable"
	// CodeInvalidKidsOverride (400): kidsOverride is not true, false or null.
	CodeInvalidKidsOverride = "invalid_kids_override"

	// --- admin API: profiles ---

	// CodeProfileHasDependents (409): a device is locked to the profile or a user is tied to it, so it cannot move to another household.
	CodeProfileHasDependents = "profile_has_dependents"

	// --- admin API: devices ---

	// CodeInvalidDeviceName (400): a device name must be 1 to 60 characters.
	CodeInvalidDeviceName = "invalid_device_name"
	// CodeDeviceLockedToProfile (409): the device is locked to a profile and cannot move to another household; unlock it first.
	CodeDeviceLockedToProfile = "device_locked_to_profile"

	// --- admin API: households ---

	// CodeHouseholdNotFound (404): the household does not exist.
	CodeHouseholdNotFound = "household_not_found"
	// CodeHouseholdNotEmpty (409): the household still has profiles or devices.
	CodeHouseholdNotEmpty = "household_not_empty"
	// CodeLastHousehold (409): the last household cannot be deleted.
	CodeLastHousehold = "last_household"
	// CodeHouseholdRequired (400): householdId is required when there is more than one household.
	CodeHouseholdRequired = "household_required"
	// CodeInvalidHouseholdName (400): a household name must be 1 to 40 characters.
	CodeInvalidHouseholdName = "invalid_household_name"

	// --- admin API: settings and hardware ---

	// CodeInvalidServerName (400): server name must be 1 to 64 characters.
	CodeInvalidServerName = "invalid_server_name"
	// CodeInvalidRatingCountry (400): ratingCountry must be a country of GET /rating-systems.
	CodeInvalidRatingCountry = "invalid_rating_country"
	// CodeInvalidMetadataLanguage (400): metadataLanguage must be a TMDB language like nl-NL or en-US.
	CodeInvalidMetadataLanguage = "invalid_metadata_language"
	// CodeInvalidCustomURL (400): the custom URL is not acceptable (the message says why).
	CodeInvalidCustomURL = "invalid_custom_url"
	// CodeInvalidAddressMode (400): addressMode must be unset, connect or custom.
	CodeInvalidAddressMode = "invalid_address_mode"
	// CodeInternetUnavailable (409): internet access cannot be set up: not in Connect mode, or Yomi Connect gave no LAN name (yet); the body also has a "reason": custom, unset, connect_unsupported or connect_not_ready.
	CodeInternetUnavailable = "internet_unavailable"
	// CodeInternetAdminUnavailable (409): the admin screen cannot be opened to the internet: no address is set up, or with Yomi Connect internet access is off.
	CodeInternetAdminUnavailable = "internet_admin_unavailable"
	// CodeVPSFixed (409): the setting is fixed in VPS mode: internet access and the admin screen from outside are always on there.
	CodeVPSFixed = "vps_fixed"
	// CodeInvalidInternetPort (400): the external port must be 1 to 65535.
	CodeInvalidInternetPort = "invalid_internet_port"
	// CodeInvalidTrailers (400): trailers must be auto, button or off.
	CodeInvalidTrailers = "invalid_trailers"
	// CodeInvalidHardwareMode (400): hardwareMode must be auto or cpu.
	CodeInvalidHardwareMode = "invalid_hardware_mode"
	// CodeInvalidMaxTranscodes (400): maxTranscodes must be a whole number from 1 to 8 (or null).
	CodeInvalidMaxTranscodes = "invalid_max_transcodes"
	// CodeInvalidUploadSpeed (400): uploadMbps must be a whole number from 1 to 10000 (or 0/null to clear).
	CodeInvalidUploadSpeed = "invalid_upload_speed"
	// CodeHardwareTestUnavailable (503): hardware testing is not available.
	CodeHardwareTestUnavailable = "hardware_test_unavailable"
	// CodeHardwareTestTimeout (504): the hardware test took too long; the previous result stays.
	CodeHardwareTestTimeout = "hardware_test_timeout"
	// CodeInvalidSubtitleLanguages (400): subtitleLanguages must be at most 6 distinct ISO 639-1 codes like nl or en.
	CodeInvalidSubtitleLanguages = "invalid_subtitle_languages"
	// CodeInvalidSubtitleTimes (400): subtitleTimes must be 1 to 6 times of day as HH:MM (24 hours).
	CodeInvalidSubtitleTimes = "invalid_subtitle_times"
	// CodeUnknownProvider (400): no provider has this id.
	CodeUnknownProvider = "unknown_provider"
	// CodeProviderUnavailable (400): this provider cannot be switched on or tested, it is not available in this build.
	CodeProviderUnavailable = "provider_unavailable"
	// CodeInvalidProviderField (400): a provider field is unknown, too long or contains characters that are not allowed (or, when testing, a field of the provider is not set).
	CodeInvalidProviderField = "invalid_provider_field"
	// CodeProviderNotAdded (400): the provider is not added yet; add it first.
	CodeProviderNotAdded = "provider_not_added"
	// CodeProviderNotRemovable (409): this provider is always there and cannot be removed.
	CodeProviderNotRemovable = "provider_not_removable"
	// CodeProviderNotTestable (400): this provider has no test.
	CodeProviderNotTestable = "provider_not_testable"
	// CodeSubtitlesOff (409): subtitle downloads are not set up: no subtitle provider is active, or the server runs without the subtitle worker.
	CodeSubtitlesOff = "subtitles_off"
	// CodeSubtitlesFailed (502): the subtitle provider refused the login or could not be reached; the message says why.
	CodeSubtitlesFailed = "subtitles_failed"
	// CodeSegmentsOff (409): the server runs without the segment worker.
	CodeSegmentsOff = "segments_off"
	// CodeSegmentSourceUnavailable (400): this segment source cannot be switched on here: audio analysis needs an ffmpeg with Chromaprint.
	CodeSegmentSourceUnavailable = "segment_source_unavailable"
)
