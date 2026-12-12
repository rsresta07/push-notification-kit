-- +goose Up
-- +goose StatementBegin

-- 1. Devices. One row per browser / installed PWA = one FCM registration token.
--    (Compact style stores id, user_id, token, user_agent, created_at.
--     Rich style user_fcm_tokens adds device_type and updated_at. This is the superset.)
CREATE TABLE IF NOT EXISTS push_tokens (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL,                       -- add: REFERENCES users(id) ON DELETE CASCADE
    token       TEXT NOT NULL UNIQUE,                -- a device that signs in as someone else moves to that user
    device_type TEXT NOT NULL DEFAULT 'web',         -- web | pwa | ios-pwa | ios-web | android-pwa | android-web | ...
    user_agent  TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_push_tokens_user_id ON push_tokens (user_id);

-- 2. Notifications = in-app inbox AND outbox for the dispatcher.
--    dedupe_key is what makes a scheduled reminder go out exactly once per recipient
--    (the Compact style does this with its push_notifications_sent table: INSERT ... ON CONFLICT DO NOTHING).
CREATE TABLE IF NOT EXISTS notifications (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL,                       -- add: REFERENCES users(id) ON DELETE CASCADE
    category    TEXT NOT NULL DEFAULT 'general',     -- your own taxonomy: 'reminder', 'billing', 'message', ...
    title       TEXT NOT NULL,
    body        TEXT NOT NULL DEFAULT '',
    url         TEXT NOT NULL DEFAULT '/',           -- opened when the notification is tapped
    tag         TEXT NOT NULL DEFAULT '',            -- same tag replaces the earlier notification on the device
    data        JSONB NOT NULL DEFAULT '{}',         -- extra string key/values sent with the push
    dedupe_key  TEXT UNIQUE,                         -- NULL = no dedupe (ad-hoc messages); NULLs never collide
    status      TEXT NOT NULL DEFAULT 'PENDING',     -- PENDING | PROCESSING | SENT | SKIPPED | FAILED
    send_after  TIMESTAMPTZ NOT NULL DEFAULT NOW(),  -- future value = scheduled message
    attempts    INT NOT NULL DEFAULT 0,
    last_error  TEXT,
    locked_at   TIMESTAMPTZ,                         -- set while PROCESSING; stale locks are re-claimed
    sent_at     TIMESTAMPTZ,
    read_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_notifications_due   ON notifications (send_after) WHERE status IN ('PENDING', 'PROCESSING');
CREATE INDEX IF NOT EXISTS idx_notifications_inbox ON notifications (user_id, created_at DESC);

-- 3. Per-user, per-category opt-out of PUSH (a missing row means enabled). Opting out of push does not
--    block the in-app inbox row or the email/SMS fallback.
CREATE TABLE IF NOT EXISTS notification_prefs (
    user_id      UUID NOT NULL,
    category     TEXT NOT NULL,
    push_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, category)
);

-- 4. One row per device a notification was pushed to: answers "why did I not get it?".
--    Only a token prefix is stored, never the full token.
CREATE TABLE IF NOT EXISTS notification_deliveries (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    notification_id UUID NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
    token_prefix    TEXT NOT NULL,
    status          TEXT NOT NULL,          -- SENT | FAILED | PRUNED
    message_id      TEXT,                   -- FCM message id on success
    error           TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_deliveries_notification ON notification_deliveries (notification_id);

-- 5. Optional: editable "how to install the app" steps (Rich style's pwa_instructions CMS).
CREATE TABLE IF NOT EXISTS pwa_instructions (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    platform    VARCHAR(50) NOT NULL,                -- ios_safari | ios_other_browser | android_chrome | ...
    step_number INT NOT NULL DEFAULT 1,
    title       VARCHAR(255) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    image_url   TEXT,
    is_active   BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_pwa_instructions_platform ON pwa_instructions (platform, step_number);

INSERT INTO pwa_instructions (platform, step_number, title, description) VALUES
 ('ios_safari', 1, 'Tap the Share button', 'On the toolbar at the bottom of Safari (top right on iPad).'),
 ('ios_safari', 2, 'Tap "Add to Home Screen"', 'Scroll down the share sheet and choose "Add to Home Screen".'),
 ('ios_safari', 3, 'Tap "Add"', 'Top right corner. The app is now on your home screen. Open it from there to turn notifications on.'),
 ('ios_other_browser', 1, 'Open this page in Safari', 'iPhones only install apps from Safari. Use the browser menu and choose "Open in Safari".'),
 ('ios_other_browser', 2, 'Install from Safari', 'Tap Share, then "Add to Home Screen", then "Add".'),
 ('android_chrome', 1, 'Open the browser menu', 'Tap the three dots in the top right corner.'),
 ('android_chrome', 2, 'Tap "Install app"', 'On some versions it is called "Add to Home screen".'),
 ('android_chrome', 3, 'Confirm', 'Tap Install. The app appears on your home screen.')
ON CONFLICT DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS pwa_instructions;
DROP TABLE IF EXISTS notification_deliveries;
DROP TABLE IF EXISTS notification_prefs;
DROP TABLE IF EXISTS notifications;
DROP TABLE IF EXISTS push_tokens;
-- +goose StatementEnd
