# Google Drive and OneDrive (opt-in cloud music sources)

The deck lists folders and audio files, searches, and downloads on demand into the
existing streaming cache. It does not mount a filesystem or need rclone. Neither
source appears until the running Web Console service has its registration configured;
both visibility switches default to off. No credentials or shared OAuth secrets ship
in the image.

## Quick setup in the Web Console (no SSH required)

1. Open the deck Web Console (`http://<deck-ip>:8080`, or `:8443` over HTTPS) and sign
   in with the 8-character access code shown on the deck under `Settings → About / Update`.
2. In the **Music** section, expand **Cloud Storage (OneDrive / Google Drive)**.
3. Paste your own OAuth application registration:
   - **OneDrive**: paste your Microsoft Entra public-client **Application (Client) ID**
     and click **Save** (no client secret needed; Device Code sign-in works behind NAT
     immediately).
   - **Google Drive**: paste your Google OAuth **Client ID**, **Client Secret**
     (write-only — never echoed back in GET responses or exported in deck-share backups),
     and exact `https://<host>/oauth/google/callback` **Redirect URI**, then click **Save**.
4. Settings are written atomically (`0600`) to `/data/enginex/state/cloud-config.json`.
   Saving or clicking **Clear** updates `cloudAvailable` live with no service restart:
   the OneDrive / Google Drive buttons appear immediately in the Web Console and under
   `Settings → Services → Cloud` on the deck.

### Optional: environment file (`/data/enginex/cloud.env`)

Both Gen-1 (`stream-sync.service`) and Gen-2 (`enginex-stream-sync.service`) also load
`EnvironmentFile=-/data/enginex/cloud.env`. Non-empty runtime environment variables
(`ENGINEX_ONEDRIVE_CLIENT_ID`, `ENGINEX_GOOGLEDRIVE_CLIENT_ID`,
`ENGINEX_GOOGLEDRIVE_CLIENT_SECRET`, `ENGINEX_GOOGLEDRIVE_REDIRECT_URI`) take
precedence over persisted `cloud-config.json` values (restart `stream-sync` after
editing `cloud.env`).

## OneDrive

Register an EngineX public client in Microsoft Entra; enable public client flows
and delegated Microsoft Graph `Files.Read`. Select supported account types
appropriate for the installation (the service uses the Microsoft public-cloud
`common` authority). Paste the Application (Client) ID into Web Console → **Music →
More → Cloud Storage (OneDrive / Google Drive)** (or set **ENGINEX_ONEDRIVE_CLIENT_ID** in
`/data/enginex/cloud.env` and restart the service). No client secret belongs on the
deck. In `Settings → Services → Cloud` enable OneDrive, open its account button,
then scan the QR and enter the displayed code on Microsoft's sign-in page. Web
Console Sign-in/Relogin works the same way. Only files readable by the consenting
account are listed; not SharePoint site discovery, national clouds or externally
shared shortcuts.

## Google Drive

Google's TV/limited-input grant cannot authorize `drive.readonly` across an
existing library. This implementation instead uses the system browser, the
authorization-code flow, S256 PKCE, a one-use state and offline access.

For a **privately administered installation**, register a Google web application,
enable the Drive v3 API and configure OAuth consent for the *restricted*
`https://www.googleapis.com/auth/drive.readonly` scope. Enter the Client ID, Client
Secret and Redirect URI in Web Console → **Music → More → Cloud Storage (OneDrive /
Google Drive)** (or set **ENGINEX_GOOGLEDRIVE_CLIENT_ID**,
**ENGINEX_GOOGLEDRIVE_CLIENT_SECRET** and **ENGINEX_GOOGLEDRIVE_REDIRECT_URI** in
`/data/enginex/cloud.env`).
The registered redirect must exactly match a stable HTTPS address ending in
`/oauth/google/callback` that reaches this installation's HTTPS listener from
the phone. The callback is not served through EngineX's generic forwarding
listener. The QR opens Google; no account password or token is pasted into the
console. Allow test users while Google's app is in testing; production access
for a public app requires Google's applicable verification and policy review.

**Fleet release boundary:** Do not distribute a common Google web-client secret
in firmware, and do not assume a phone's localhost points to a deck. If a
single verified application must support arbitrary customers behind NAT, design
a separately reviewed confidential HTTPS callback broker with device binding and
authenticated token delivery, or use another approved user-mediated transport.
This patch does not create that service, register any OAuth project, or provide
an out-of-the-box public Google login for all decks.

## Operations and validation

- OAuth app settings (`cloud-config.json`) and owner tokens (`<provider>-owner.json`)
  are replaced atomically (`0600` in the configured state directory); guest
  credentials remain in memory. `GET /api/cloud/config` never returns
  `googleDriveClientSecret`, and deck-share backups never export cloud OAuth secrets.
  Logout removes the owner's local credentials while preserving the deck's OAuth app
  configuration; users can separately revoke provider-side consent.
- Folder/list refresh, OmniSource and playback use read-only APIs. Google
  personal Drive and Microsoft default personal/business drive are the initial
  targets, not cross-drive or enterprise site enumeration. Listing is bounded;
  a huge folder or an unexpected alternate pagination host/path returns an error
  instead of exporting a bearer token or growing memory indefinitely.
- Do not share credentials, OAuth responses, or signed download URLs in bug
  reports. Record model/build, provider, file extension, HTTP status and
  whether the file was in a nested folder instead.
- Before release: run one real sign-in, relogin, revoke/refresh and guest/logout
  per provider; test a multi-page personal and business folder, MP3/FLAC/WAV/
  AIFF, ADTS AAC, M4A/AAC, ALAC and Vorbis on target firmware. Validate
  country/tenant download hosts, seek/range behavior and USB/FAT eviction.
  A host fixture cannot certify vendor credentials, CDN coverage or deck codecs.

Provider documentation: [Microsoft device authorization](https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-device-code),
[Graph downloads](https://learn.microsoft.com/en-us/graph/api/driveitem-get-content?view=graph-rest-1.0),
[Google web-server OAuth](https://developers.google.com/identity/protocols/oauth2/web-server),
[Google limited-input scopes](https://developers.google.com/identity/protocols/oauth2/limited-input-device#allowedscopes),
[Drive scope classifications](https://developers.google.com/workspace/drive/api/guides/api-specific-auth).
