-- Initial schema for a fresh installation. Add future changes as new migrations.
CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public;

CREATE TABLE admin_audit_events (
    id bigint NOT NULL,
    actor_id integer NOT NULL,
    actor_login text NOT NULL,
    method text NOT NULL,
    path text NOT NULL,
    subject_id text DEFAULT ''::text NOT NULL,
    status_code integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE SEQUENCE admin_audit_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE admin_audit_events_id_seq OWNED BY admin_audit_events.id;

CREATE TABLE admin_mfa (
    admin_id integer NOT NULL,
    secret text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    last_counter bigint DEFAULT 0 NOT NULL
);

CREATE TABLE admin_users (
    id integer NOT NULL,
    login text NOT NULL,
    password_hash text NOT NULL,
    role text DEFAULT 'moderator'::text NOT NULL,
    name text DEFAULT ''::text NOT NULL,
    telegram_id bigint DEFAULT 0,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE SEQUENCE admin_users_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE admin_users_id_seq OWNED BY admin_users.id;

CREATE TABLE automation_executions (
    id integer NOT NULL,
    rule_id integer,
    user_id uuid,
    executed_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE SEQUENCE automation_executions_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE automation_executions_id_seq OWNED BY automation_executions.id;

CREATE TABLE automation_pending (
    rule_id integer NOT NULL,
    user_id uuid NOT NULL
);

CREATE TABLE automation_rules (
    id integer NOT NULL,
    name text NOT NULL,
    condition_type text NOT NULL,
    condition_value integer NOT NULL,
    action_type text NOT NULL,
    action_value integer NOT NULL,
    notification_text text,
    is_active boolean DEFAULT true,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE SEQUENCE automation_rules_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE automation_rules_id_seq OWNED BY automation_rules.id;

CREATE TABLE bypass_accounts (
    user_id uuid NOT NULL,
    vpn_username text NOT NULL,
    short_uuid text NOT NULL,
    purchased_bytes bigint DEFAULT 0 NOT NULL,
    used_bytes bigint DEFAULT 0 NOT NULL,
    provisioned boolean DEFAULT false NOT NULL,
    synced_at timestamp with time zone,
    sync_attempted_at timestamp with time zone,
    dirty boolean DEFAULT true NOT NULL,
    observed_bytes bigint DEFAULT 0 NOT NULL,
    generation bigint DEFAULT 0 NOT NULL,
    low_warning_bytes bigint DEFAULT 0 NOT NULL,
    CONSTRAINT bypass_accounts_observed_bytes_check CHECK ((observed_bytes >= 0)),
    CONSTRAINT bypass_accounts_purchased_bytes_check CHECK (((purchased_bytes >= 0) AND (purchased_bytes <= '1000000000000000'::bigint))),
    CONSTRAINT bypass_accounts_used_bytes_check CHECK ((used_bytes >= 0))
);

CREATE TABLE bypass_config (
    id boolean DEFAULT true NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    squad_ids jsonb DEFAULT '[]'::jsonb NOT NULL,
    CONSTRAINT bypass_config_id_check CHECK (id)
);

CREATE TABLE bypass_exhaustion_notifications (
    user_id uuid NOT NULL,
    quota_bytes bigint NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    sent_at timestamp with time zone,
    cancelled_at timestamp with time zone,
    attempts integer DEFAULT 0 NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT bypass_exhaustion_notifications_quota_bytes_check CHECK ((quota_bytes > 0))
);

CREATE TABLE bypass_grants (
    transaction_id text NOT NULL,
    user_id uuid NOT NULL,
    traffic_bytes bigint NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT bypass_grants_traffic_bytes_check CHECK ((traffic_bytes > 0))
);

CREATE TABLE bypass_packages (
    id uuid NOT NULL,
    name text NOT NULL,
    traffic_bytes bigint NOT NULL,
    price numeric(12,2) DEFAULT 0 NOT NULL,
    is_active boolean DEFAULT false NOT NULL,
    CONSTRAINT bypass_packages_check CHECK (((NOT is_active) OR (price > (0)::numeric))),
    CONSTRAINT bypass_packages_price_check CHECK ((price >= (0)::numeric)),
    CONSTRAINT bypass_packages_traffic_bytes_check CHECK (((traffic_bytes > 0) AND (traffic_bytes <= '1000000000000000'::bigint)))
);

CREATE TABLE checkout_attempts (
    id uuid NOT NULL,
    user_id uuid NOT NULL,
    target text NOT NULL,
    amount numeric(12,2) NOT NULL,
    provider_id text NOT NULL,
    state text DEFAULT 'creating'::text NOT NULL,
    request_snapshot jsonb NOT NULL,
    transaction_id text DEFAULT ''::text NOT NULL,
    pay_url text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    discount_id uuid,
    CONSTRAINT checkout_attempts_amount_check CHECK ((amount > (0)::numeric))
);

CREATE TABLE combined_subscriptions (
    user_id uuid NOT NULL,
    token text NOT NULL,
    CONSTRAINT combined_subscriptions_token_check CHECK ((length(token) = 64))
);

CREATE TABLE files (
    id text NOT NULL,
    original_filename text NOT NULL,
    mime_type text NOT NULL,
    size bigint NOT NULL,
    storage_backend text NOT NULL,
    storage_key text NOT NULL,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE TABLE guide_images (
    id uuid NOT NULL,
    created_by integer,
    request_hash text NOT NULL,
    storage_backend text NOT NULL,
    storage_key text NOT NULL,
    mime_type text NOT NULL,
    size bigint NOT NULL,
    original_size bigint NOT NULL,
    width integer NOT NULL,
    height integer NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    delete_requested_at timestamp with time zone,
    purged_at timestamp with time zone,
    CONSTRAINT guide_images_check CHECK ((((width)::bigint * height) <= 24000000)),
    CONSTRAINT guide_images_height_check CHECK (((height >= 1) AND (height <= 20000))),
    CONSTRAINT guide_images_mime_type_check CHECK ((mime_type = ANY (ARRAY['image/jpeg'::text, 'image/png'::text]))),
    CONSTRAINT guide_images_original_size_check CHECK (((original_size >= 1) AND (original_size <= 20971520))),
    CONSTRAINT guide_images_purged_after_request CHECK (((purged_at IS NULL) OR (delete_requested_at IS NOT NULL))),
    CONSTRAINT guide_images_request_hash_check CHECK ((length(request_hash) = 64)),
    CONSTRAINT guide_images_size_check CHECK (((size >= 1) AND (size <= 20971520))),
    CONSTRAINT guide_images_storage_backend_check CHECK ((storage_backend = ANY (ARRAY['local'::text]))),
    CONSTRAINT guide_images_width_check CHECK (((width >= 1) AND (width <= 20000)))
);

CREATE TABLE initial_benefit_pending (
    user_id uuid NOT NULL,
    days integer NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT initial_benefit_pending_days_check CHECK ((days > 0))
);

CREATE TABLE mailing_deliveries (
    mailing_id integer NOT NULL,
    user_id uuid NOT NULL,
    status text NOT NULL,
    delivered_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT mailing_deliveries_status_check CHECK ((status = ANY (ARRAY['sent'::text, 'blocked'::text])))
);

CREATE TABLE mailings (
    id integer NOT NULL,
    text_content text DEFAULT ''::text,
    media_type text DEFAULT ''::text,
    media_file_id text DEFAULT ''::text,
    reply_markup text DEFAULT ''::text,
    status text DEFAULT 'pending'::text,
    last_processed_serial integer DEFAULT 0,
    success_count integer DEFAULT 0,
    failed_count integer DEFAULT 0,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text),
    request_key uuid
);

CREATE SEQUENCE mailings_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE mailings_id_seq OWNED BY mailings.id;

CREATE TABLE notification_consent_events (
    id bigint NOT NULL,
    user_id uuid NOT NULL,
    marketing boolean NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE SEQUENCE notification_consent_events_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE notification_consent_events_id_seq OWNED BY notification_consent_events.id;

CREATE TABLE notification_outbox (
    event_key text NOT NULL,
    user_id uuid NOT NULL,
    body text NOT NULL,
    delivered_at timestamp with time zone,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    lease text DEFAULT ''::text NOT NULL,
    kind text DEFAULT 'automation'::text NOT NULL,
    expected_expiry timestamp with time zone,
    quota_bytes bigint,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    cancelled_at timestamp with time zone,
    failed_at timestamp with time zone,
    last_error text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    click_token uuid DEFAULT gen_random_uuid() NOT NULL,
    clicked_at timestamp with time zone,
    conversion_id text
);

CREATE TABLE notification_preferences (
    user_id uuid NOT NULL,
    reminders boolean DEFAULT true NOT NULL,
    traffic boolean DEFAULT true NOT NULL,
    support boolean DEFAULT true NOT NULL,
    marketing boolean DEFAULT false NOT NULL,
    timezone text DEFAULT 'Europe/Moscow'::text NOT NULL,
    quiet_hours boolean DEFAULT false NOT NULL,
    quiet_start smallint DEFAULT 22 NOT NULL,
    quiet_end smallint DEFAULT 9 NOT NULL,
    marketing_consent_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    CONSTRAINT notification_preferences_quiet_end_check CHECK (((quiet_end >= 0) AND (quiet_end <= 23))),
    CONSTRAINT notification_preferences_quiet_start_check CHECK (((quiet_start >= 0) AND (quiet_start <= 23)))
);

CREATE TABLE notification_scenarios (
    id text NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    hours integer DEFAULT 0 NOT NULL,
    body text NOT NULL,
    button text NOT NULL,
    action text NOT NULL,
    revision bigint DEFAULT 1 NOT NULL,
    CONSTRAINT notification_scenarios_action_check CHECK ((action = ANY (ARRAY['billing'::text, 'setup'::text, 'home'::text, 'bypass'::text, 'support'::text]))),
    CONSTRAINT notification_scenarios_body_check CHECK (((length(body) >= 1) AND (length(body) <= 2000))),
    CONSTRAINT notification_scenarios_button_check CHECK (((length(button) >= 1) AND (length(button) <= 64))),
    CONSTRAINT notification_scenarios_hours_check CHECK (((hours >= 0) AND (hours <= 2160)))
);

CREATE TABLE operation_leases (
    key text NOT NULL,
    owner uuid NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE payments (
    transaction_id text NOT NULL,
    user_id uuid,
    amount double precision,
    status text DEFAULT 'pending'::text,
    target_tariff text DEFAULT ''::text,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text),
    order_snapshot jsonb,
    provider_id text DEFAULT 'platega'::text NOT NULL,
    last_checked_at timestamp with time zone,
    traffic_bytes bigint,
    paid_at timestamp with time zone,
    CONSTRAINT payments_traffic_bytes_check CHECK ((traffic_bytes > 0))
);

CREATE TABLE promocodes (
    code text NOT NULL,
    promo_type text,
    reward_value double precision,
    max_uses integer,
    current_uses integer DEFAULT 0,
    expires_at timestamp with time zone,
    only_new boolean,
    tariff_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL
);

CREATE TABLE revoked_sessions (
    token_hash text NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE session_barriers (
    kind text NOT NULL,
    subject text NOT NULL,
    not_before timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE settings (
    key text NOT NULL,
    value text
);

CREATE TABLE subscription_aliases (
    token text NOT NULL,
    user_id uuid NOT NULL,
    CONSTRAINT subscription_aliases_token_check CHECK ((length(token) = 64))
);

CREATE TABLE support_internal_notes (
    id bigint NOT NULL,
    ticket_id text NOT NULL,
    admin_id integer NOT NULL,
    text text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT support_internal_notes_text_check CHECK (((length(text) > 0) AND (length(text) <= 4096)))
);

CREATE SEQUENCE support_internal_notes_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE support_internal_notes_id_seq OWNED BY support_internal_notes.id;

CREATE TABLE support_notifications (
    message_id integer NOT NULL,
    user_id uuid NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    lease text DEFAULT ''::text NOT NULL,
    delivered_at timestamp with time zone,
    last_error text DEFAULT ''::text NOT NULL,
    cancelled_at timestamp with time zone,
    failed_at timestamp with time zone
);

CREATE TABLE support_read_cursors (
    ticket_id text NOT NULL,
    viewer text NOT NULL,
    message_id integer DEFAULT 0 NOT NULL
);

CREATE TABLE support_templates (
    id integer NOT NULL,
    title text NOT NULL,
    text text NOT NULL,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE SEQUENCE support_templates_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE support_templates_id_seq OWNED BY support_templates.id;

CREATE TABLE support_upload_usage (
    user_id uuid NOT NULL,
    day date DEFAULT CURRENT_DATE NOT NULL,
    bytes bigint NOT NULL
);

CREATE TABLE tariff_squads (
    tariff_id uuid NOT NULL,
    squad_id uuid NOT NULL
);

CREATE TABLE tariffs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name text NOT NULL,
    description text,
    price double precision NOT NULL,
    duration_days integer NOT NULL,
    included_devices integer NOT NULL,
    extra_device_price double precision NOT NULL,
    is_active boolean DEFAULT true,
    sort_order integer DEFAULT 0
);

CREATE TABLE ticket_messages (
    id integer NOT NULL,
    ticket_id text NOT NULL,
    sender_type text NOT NULL,
    sender_id text NOT NULL,
    sender_name text DEFAULT ''::text,
    text text DEFAULT ''::text,
    media_type text DEFAULT ''::text,
    media_file_id text DEFAULT ''::text,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text),
    request_key uuid,
    request_fingerprint text DEFAULT ''::text NOT NULL
);

CREATE SEQUENCE ticket_messages_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE ticket_messages_id_seq OWNED BY ticket_messages.id;

CREATE TABLE tickets (
    id text NOT NULL,
    user_id uuid,
    status text,
    support_thread_id bigint,
    assigned_admin_id integer DEFAULT 0,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text),
    updated_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE TABLE user_benefits (
    id integer NOT NULL,
    user_id uuid,
    benefit_type text NOT NULL,
    reason text,
    days_added integer DEFAULT 0 NOT NULL,
    granted_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE SEQUENCE user_benefits_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE user_benefits_id_seq OWNED BY user_benefits.id;

CREATE TABLE user_logs (
    id integer NOT NULL,
    user_id uuid,
    action text,
    description text,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE SEQUENCE user_logs_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE user_logs_id_seq OWNED BY user_logs.id;

CREATE TABLE user_promocodes (
    user_id uuid NOT NULL,
    code text NOT NULL,
    activated_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text)
);

CREATE TABLE users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    serial_id integer NOT NULL,
    telegram_id bigint,
    email text,
    tg_username text,
    vpn_username text,
    subscription_url text,
    created_at timestamp with time zone DEFAULT (now() AT TIME ZONE 'utc'::text),
    expire_at timestamp with time zone,
    active_discount integer DEFAULT 0 NOT NULL,
    is_active boolean DEFAULT true,
    devices_count integer DEFAULT 0,
    web_token text,
    agreements_accepted boolean DEFAULT false,
    onboarding_completed boolean DEFAULT false,
    fraud_score integer DEFAULT 0,
    tariff_id uuid,
    scheduled_device_limit integer DEFAULT 0,
    agreements_accepted_at timestamp with time zone,
    agreements_version text DEFAULT ''::text NOT NULL,
    entitled_squads jsonb,
    agreements_document_refs jsonb,
    active_discount_id uuid,
    active_promo_code text DEFAULT ''::text NOT NULL,
    discount_tariff_ids uuid[] DEFAULT '{}'::uuid[] NOT NULL,
    discount_granted_at timestamp with time zone,
    CONSTRAINT check_devices_non_negative CHECK ((devices_count >= 0)),
    CONSTRAINT user_discount_consistent CHECK ((((active_discount = 0) AND (active_discount_id IS NULL) AND (active_promo_code = ''::text) AND (cardinality(discount_tariff_ids) = 0) AND (discount_granted_at IS NULL)) OR (((active_discount >= 1) AND (active_discount <= 99)) AND (active_discount_id IS NOT NULL) AND (active_promo_code <> ''::text) AND (discount_granted_at IS NOT NULL))))
);

CREATE SEQUENCE users_serial_id_seq
    AS integer
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE users_serial_id_seq OWNED BY users.serial_id;

CREATE TABLE vpn_cleanup (
    username text NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE vpn_reconcile (
    user_id uuid NOT NULL,
    generation bigint DEFAULT 1 NOT NULL,
    next_attempt_at timestamp with time zone DEFAULT now() NOT NULL,
    attempts integer DEFAULT 0 NOT NULL
);

CREATE SEQUENCE vpn_sync_revision_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

CREATE TABLE vpn_sync_outbox (
    user_id uuid NOT NULL,
    revision bigint DEFAULT nextval('vpn_sync_revision_seq'::regclass) NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY admin_audit_events ALTER COLUMN id SET DEFAULT nextval('admin_audit_events_id_seq'::regclass);

ALTER TABLE ONLY admin_users ALTER COLUMN id SET DEFAULT nextval('admin_users_id_seq'::regclass);

ALTER TABLE ONLY automation_executions ALTER COLUMN id SET DEFAULT nextval('automation_executions_id_seq'::regclass);

ALTER TABLE ONLY automation_rules ALTER COLUMN id SET DEFAULT nextval('automation_rules_id_seq'::regclass);

ALTER TABLE ONLY mailings ALTER COLUMN id SET DEFAULT nextval('mailings_id_seq'::regclass);

ALTER TABLE ONLY notification_consent_events ALTER COLUMN id SET DEFAULT nextval('notification_consent_events_id_seq'::regclass);

ALTER TABLE ONLY support_internal_notes ALTER COLUMN id SET DEFAULT nextval('support_internal_notes_id_seq'::regclass);

ALTER TABLE ONLY support_templates ALTER COLUMN id SET DEFAULT nextval('support_templates_id_seq'::regclass);

ALTER TABLE ONLY ticket_messages ALTER COLUMN id SET DEFAULT nextval('ticket_messages_id_seq'::regclass);

ALTER TABLE ONLY user_benefits ALTER COLUMN id SET DEFAULT nextval('user_benefits_id_seq'::regclass);

ALTER TABLE ONLY user_logs ALTER COLUMN id SET DEFAULT nextval('user_logs_id_seq'::regclass);

ALTER TABLE ONLY users ALTER COLUMN serial_id SET DEFAULT nextval('users_serial_id_seq'::regclass);

ALTER TABLE ONLY admin_audit_events
    ADD CONSTRAINT admin_audit_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY admin_mfa
    ADD CONSTRAINT admin_mfa_pkey PRIMARY KEY (admin_id);

ALTER TABLE ONLY admin_users
    ADD CONSTRAINT admin_users_login_key UNIQUE (login);

ALTER TABLE ONLY admin_users
    ADD CONSTRAINT admin_users_pkey PRIMARY KEY (id);

ALTER TABLE ONLY automation_executions
    ADD CONSTRAINT automation_executions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY automation_pending
    ADD CONSTRAINT automation_pending_pkey PRIMARY KEY (rule_id, user_id);

ALTER TABLE ONLY automation_rules
    ADD CONSTRAINT automation_rules_pkey PRIMARY KEY (id);

ALTER TABLE ONLY bypass_accounts
    ADD CONSTRAINT bypass_accounts_pkey PRIMARY KEY (user_id);

ALTER TABLE ONLY bypass_accounts
    ADD CONSTRAINT bypass_accounts_short_uuid_key UNIQUE (short_uuid);

ALTER TABLE ONLY bypass_accounts
    ADD CONSTRAINT bypass_accounts_vpn_username_key UNIQUE (vpn_username);

ALTER TABLE ONLY bypass_config
    ADD CONSTRAINT bypass_config_pkey PRIMARY KEY (id);

ALTER TABLE ONLY bypass_exhaustion_notifications
    ADD CONSTRAINT bypass_exhaustion_notifications_pkey PRIMARY KEY (user_id, quota_bytes);

ALTER TABLE ONLY bypass_grants
    ADD CONSTRAINT bypass_grants_pkey PRIMARY KEY (transaction_id);

ALTER TABLE ONLY bypass_packages
    ADD CONSTRAINT bypass_packages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY checkout_attempts
    ADD CONSTRAINT checkout_attempts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY combined_subscriptions
    ADD CONSTRAINT combined_subscriptions_pkey PRIMARY KEY (user_id);

ALTER TABLE ONLY combined_subscriptions
    ADD CONSTRAINT combined_subscriptions_token_key UNIQUE (token);

ALTER TABLE ONLY files
    ADD CONSTRAINT files_pkey PRIMARY KEY (id);

ALTER TABLE ONLY guide_images
    ADD CONSTRAINT guide_images_pkey PRIMARY KEY (id);

ALTER TABLE ONLY guide_images
    ADD CONSTRAINT guide_images_storage_key_key UNIQUE (storage_key);

ALTER TABLE ONLY initial_benefit_pending
    ADD CONSTRAINT initial_benefit_pending_pkey PRIMARY KEY (user_id);

ALTER TABLE ONLY mailing_deliveries
    ADD CONSTRAINT mailing_deliveries_pkey PRIMARY KEY (mailing_id, user_id);

ALTER TABLE ONLY mailings
    ADD CONSTRAINT mailings_pkey PRIMARY KEY (id);

ALTER TABLE ONLY notification_consent_events
    ADD CONSTRAINT notification_consent_events_pkey PRIMARY KEY (id);

ALTER TABLE ONLY notification_outbox
    ADD CONSTRAINT notification_outbox_pkey PRIMARY KEY (event_key);

ALTER TABLE ONLY notification_preferences
    ADD CONSTRAINT notification_preferences_pkey PRIMARY KEY (user_id);

ALTER TABLE ONLY notification_scenarios
    ADD CONSTRAINT notification_scenarios_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operation_leases
    ADD CONSTRAINT operation_leases_pkey PRIMARY KEY (key);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_pkey PRIMARY KEY (transaction_id);

ALTER TABLE ONLY promocodes
    ADD CONSTRAINT promocodes_pkey PRIMARY KEY (code);

ALTER TABLE ONLY revoked_sessions
    ADD CONSTRAINT revoked_sessions_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY session_barriers
    ADD CONSTRAINT session_barriers_pkey PRIMARY KEY (kind, subject);

ALTER TABLE ONLY settings
    ADD CONSTRAINT settings_pkey PRIMARY KEY (key);

ALTER TABLE ONLY subscription_aliases
    ADD CONSTRAINT subscription_aliases_pkey PRIMARY KEY (token);

ALTER TABLE ONLY support_internal_notes
    ADD CONSTRAINT support_internal_notes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY support_notifications
    ADD CONSTRAINT support_notifications_pkey PRIMARY KEY (message_id);

ALTER TABLE ONLY support_read_cursors
    ADD CONSTRAINT support_read_cursors_pkey PRIMARY KEY (ticket_id, viewer);

ALTER TABLE ONLY support_templates
    ADD CONSTRAINT support_templates_pkey PRIMARY KEY (id);

ALTER TABLE ONLY support_upload_usage
    ADD CONSTRAINT support_upload_usage_pkey PRIMARY KEY (user_id, day);

ALTER TABLE ONLY tariff_squads
    ADD CONSTRAINT tariff_squads_pkey PRIMARY KEY (tariff_id, squad_id);

ALTER TABLE ONLY tariffs
    ADD CONSTRAINT tariffs_pkey PRIMARY KEY (id);

ALTER TABLE tariffs
    ADD CONSTRAINT tariffs_valid_terms CHECK (((length(btrim(name)) > 0) AND (duration_days > 0) AND (included_devices > 0) AND (price >= (0)::double precision) AND (price < 'Infinity'::double precision) AND (extra_device_price >= (0)::double precision) AND (extra_device_price < 'Infinity'::double precision))) NOT VALID;

ALTER TABLE ONLY ticket_messages
    ADD CONSTRAINT ticket_messages_pkey PRIMARY KEY (id);

ALTER TABLE ONLY tickets
    ADD CONSTRAINT tickets_pkey PRIMARY KEY (id);

ALTER TABLE ONLY automation_executions
    ADD CONSTRAINT uq_rule_user_execution UNIQUE (rule_id, user_id);

ALTER TABLE ONLY user_benefits
    ADD CONSTRAINT user_benefits_pkey PRIMARY KEY (id);

ALTER TABLE ONLY user_logs
    ADD CONSTRAINT user_logs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY user_promocodes
    ADD CONSTRAINT user_promocodes_pkey PRIMARY KEY (user_id, code);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_email_key UNIQUE (email);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_serial_id_key UNIQUE (serial_id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_telegram_id_key UNIQUE (telegram_id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_web_token_key UNIQUE (web_token);

ALTER TABLE ONLY vpn_cleanup
    ADD CONSTRAINT vpn_cleanup_pkey PRIMARY KEY (username);

ALTER TABLE ONLY vpn_reconcile
    ADD CONSTRAINT vpn_reconcile_pkey PRIMARY KEY (user_id);

ALTER TABLE ONLY vpn_sync_outbox
    ADD CONSTRAINT vpn_sync_outbox_pkey PRIMARY KEY (user_id);

CREATE INDEX admin_audit_events_created ON admin_audit_events USING btree (id DESC);

CREATE UNIQUE INDEX benefit_automation_once ON user_benefits USING btree (user_id, benefit_type) WHERE (benefit_type ~~ 'automation:%'::text);

CREATE INDEX bypass_exhaustion_pending ON bypass_exhaustion_notifications USING btree (next_attempt_at, created_at) WHERE ((sent_at IS NULL) AND (cancelled_at IS NULL));

CREATE INDEX bypass_sync_due ON bypass_accounts USING btree (sync_attempted_at) WHERE (dirty OR (purchased_bytes > used_bytes));

CREATE INDEX checkout_attempts_user_idx ON checkout_attempts USING btree (user_id, created_at DESC);

CREATE UNIQUE INDEX checkout_discount_once ON checkout_attempts USING btree (discount_id) WHERE (discount_id IS NOT NULL);

CREATE INDEX guide_images_created_at_idx ON guide_images USING btree (created_at);

CREATE INDEX guide_images_live_created_idx ON guide_images USING btree (created_at DESC) WHERE (purged_at IS NULL);

CREATE INDEX idx_payments_status ON payments USING btree (status);

CREATE INDEX idx_ticket_messages_ticket_id ON ticket_messages USING btree (ticket_id, created_at);

CREATE UNIQUE INDEX idx_unique_open_ticket ON tickets USING btree (user_id) WHERE (status = 'open'::text);

CREATE INDEX idx_user_logs_user_id ON user_logs USING btree (user_id);

CREATE INDEX idx_users_created_at ON users USING btree (created_at DESC);

CREATE INDEX idx_users_expire_at ON users USING btree (expire_at) WHERE (expire_at IS NOT NULL);

CREATE INDEX idx_users_fraud_score ON users USING btree (fraud_score) WHERE (fraud_score > 0);

CREATE INDEX idx_users_is_active ON users USING btree (is_active) WHERE (is_active = true);

CREATE INDEX idx_users_serial ON users USING btree (serial_id);

CREATE UNIQUE INDEX mailings_request_key_unique ON mailings USING btree (request_key) WHERE (request_key IS NOT NULL);

CREATE UNIQUE INDEX notification_click_token_idx ON notification_outbox USING btree (click_token);

CREATE INDEX notification_customer_pending_idx ON notification_outbox USING btree (next_attempt_at) WHERE ((delivered_at IS NULL) AND (cancelled_at IS NULL) AND (failed_at IS NULL) AND (kind <> 'automation'::text));

CREATE INDEX notification_history_idx ON notification_outbox USING btree (created_at DESC, event_key);

CREATE INDEX notification_outbox_pending ON notification_outbox USING btree (next_attempt_at) WHERE (delivered_at IS NULL);

CREATE INDEX notification_user_click_idx ON notification_outbox USING btree (user_id, clicked_at DESC) WHERE (clicked_at IS NOT NULL);

CREATE INDEX notifications_users_expiry_idx ON users USING btree (expire_at, serial_id) WHERE (is_active AND (expire_at IS NOT NULL));

CREATE INDEX payments_paid_at_idx ON payments USING btree (paid_at) WHERE (paid_at IS NOT NULL);

CREATE INDEX subscription_aliases_user_idx ON subscription_aliases USING btree (user_id);

CREATE INDEX support_notes_ticket_idx ON support_internal_notes USING btree (ticket_id, id DESC);

CREATE INDEX support_notifications_pending_idx ON support_notifications USING btree (next_attempt_at) WHERE (delivered_at IS NULL);

CREATE UNIQUE INDEX ticket_messages_request_key_idx ON ticket_messages USING btree (sender_type, sender_id, request_key) WHERE (request_key IS NOT NULL);

CREATE INDEX ticket_messages_ticket_cursor_idx ON ticket_messages USING btree (ticket_id, id DESC);

CREATE INDEX ticket_messages_unread_idx ON ticket_messages USING btree (ticket_id, sender_type, id);

CREATE INDEX tickets_user_history_idx ON tickets USING btree (user_id, created_at DESC);

CREATE UNIQUE INDEX uq_initial_trial ON user_benefits USING btree (user_id) WHERE (benefit_type = 'initial_trial'::text);

CREATE FUNCTION bump_bypass_generation() RETURNS trigger
    LANGUAGE plpgsql
    AS $$ BEGIN NEW.generation=OLD.generation+1; RETURN NEW; END $$;

CREATE FUNCTION bypass_warning_threshold() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF NEW.purchased_bytes>OLD.purchased_bytes THEN NEW.low_warning_bytes=(NEW.purchased_bytes-OLD.purchased_bytes)/5; END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION consume_paid_discount() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE grant_id UUID;
BEGIN
 IF NEW.status IN ('paid','provisioning','fulfilled') AND OLD.status NOT IN ('paid','provisioning','fulfilled') THEN
  SELECT discount_id INTO grant_id FROM checkout_attempts WHERE transaction_id=NEW.transaction_id AND user_id=NEW.user_id;
  IF grant_id IS NOT NULL THEN
   UPDATE users SET active_discount=0,active_discount_id=NULL,active_promo_code='',discount_tariff_ids='{}',discount_granted_at=NULL
    WHERE id=NEW.user_id AND active_discount_id=grant_id;
  END IF;
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION merge_customer_preferences(primary_id uuid, secondary_id uuid) RETURNS void
    LANGUAGE plpgsql
    AS $$
BEGIN
  INSERT INTO notification_preferences AS p(user_id,reminders,traffic,support,marketing,timezone,quiet_hours,quiet_start,quiet_end,marketing_consent_at)
   SELECT primary_id,reminders,traffic,support,marketing,timezone,quiet_hours,quiet_start,quiet_end,marketing_consent_at
   FROM notification_preferences WHERE user_id=secondary_id
   ON CONFLICT(user_id) DO UPDATE SET reminders=p.reminders AND EXCLUDED.reminders,traffic=p.traffic AND EXCLUDED.traffic,
    support=p.support AND EXCLUDED.support,marketing=p.marketing AND EXCLUDED.marketing,revision=p.revision+1;
END $$;

CREATE FUNCTION merge_promo_discount(primary_id uuid, secondary_id uuid) RETURNS void
    LANGUAGE plpgsql
    AS $$
DECLARE p users%ROWTYPE; s users%ROWTYPE;
BEGIN
 SELECT * INTO STRICT p FROM users WHERE id=primary_id;
 SELECT * INTO STRICT s FROM users WHERE id=secondary_id;
 IF COALESCE(p.active_discount,0)>0 AND COALESCE(s.active_discount,0)>0 THEN
  RAISE EXCEPTION 'На обоих аккаунтах есть активные промокоды: обратитесь в поддержку';
 END IF;
 IF (p.active_discount>0 AND p.active_promo_code<>'' AND EXISTS(SELECT 1 FROM user_promocodes WHERE user_id=secondary_id AND code=p.active_promo_code))
 OR (s.active_discount>0 AND s.active_promo_code<>'' AND EXISTS(SELECT 1 FROM user_promocodes WHERE user_id=primary_id AND code=s.active_promo_code)) THEN
  RAISE EXCEPTION 'Промокод уже активирован на другом аккаунте: обратитесь в поддержку';
 END IF;
 IF COALESCE(s.active_discount,0)>0 THEN
  UPDATE users SET active_discount=s.active_discount,active_discount_id=s.active_discount_id,active_promo_code=s.active_promo_code,
   discount_tariff_ids=s.discount_tariff_ids,discount_granted_at=s.discount_granted_at WHERE id=primary_id;
  UPDATE users SET active_discount=0,active_discount_id=NULL,active_promo_code='',discount_tariff_ids='{}',discount_granted_at=NULL WHERE id=secondary_id;
 END IF;
END $$;

CREATE FUNCTION payment_fulfilled_notification() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE scenario TEXT; ending TIMESTAMPTZ;
BEGIN
 IF NEW.status='fulfilled' AND OLD.status IS DISTINCT FROM 'fulfilled' THEN
  SELECT expire_at INTO ending FROM users WHERE id=NEW.user_id;
  scenario := CASE WHEN NEW.target_tariff LIKE 'bypass:%' THEN 'purchase_traffic'
   WHEN NEW.target_tariff='buy_device' THEN 'purchase_device'
   WHEN EXISTS(SELECT 1 FROM payments p WHERE p.user_id=NEW.user_id AND p.transaction_id<>NEW.transaction_id
    AND p.status='fulfilled' AND p.target_tariff<>'buy_device' AND p.target_tariff NOT LIKE 'bypass:%') THEN 'purchase_renewal'
   ELSE 'purchase_first' END;
  INSERT INTO notification_outbox(event_key,user_id,body,kind,payload)
   VALUES('payment:'||NEW.transaction_id,NEW.user_id,'',scenario,jsonb_build_object('expiry',ending,'transaction_id',NEW.transaction_id))
   ON CONFLICT DO NOTHING;
  UPDATE notification_outbox SET conversion_id=NEW.transaction_id WHERE event_key=(
   SELECT event_key FROM notification_outbox WHERE user_id=NEW.user_id AND clicked_at IS NOT NULL
    AND clicked_at<=COALESCE(NEW.paid_at,NOW()) AND clicked_at>COALESCE(NEW.paid_at,NOW())-INTERVAL '7 days'
    AND conversion_id IS NULL AND kind IN ('expiry_72h','expiry_24h','expiry_3h','expired','trial_3h','trial_expired','winback')
   ORDER BY clicked_at DESC LIMIT 1
  ) AND NEW.target_tariff<>'buy_device' AND NEW.target_tariff NOT LIKE 'bypass:%';
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION queue_bypass_sync() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF NEW.expire_at IS DISTINCT FROM OLD.expire_at OR NEW.devices_count IS DISTINCT FROM OLD.devices_count OR NEW.is_active IS DISTINCT FROM OLD.is_active THEN
  UPDATE bypass_accounts SET dirty=TRUE WHERE user_id=NEW.id;
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION queue_primary_sync() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF NEW.expire_at IS DISTINCT FROM OLD.expire_at OR NEW.devices_count IS DISTINCT FROM OLD.devices_count OR NEW.is_active IS DISTINCT FROM OLD.is_active OR NEW.tariff_id IS DISTINCT FROM OLD.tariff_id THEN
  INSERT INTO vpn_reconcile(user_id) VALUES(NEW.id) ON CONFLICT(user_id) DO UPDATE SET generation=vpn_reconcile.generation+1,next_attempt_at=NOW(),attempts=0;
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION queue_vpn_sync() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF NEW.expire_at IS DISTINCT FROM OLD.expire_at OR NEW.devices_count IS DISTINCT FROM OLD.devices_count OR NEW.tariff_id IS DISTINCT FROM OLD.tariff_id THEN
 INSERT INTO vpn_sync_outbox(user_id) VALUES (NEW.id)
 ON CONFLICT(user_id) DO UPDATE SET revision=nextval('vpn_sync_revision_seq'), updated_at=NOW();
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION record_notification_consent() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
 IF TG_OP='INSERT' OR NEW.marketing IS DISTINCT FROM OLD.marketing THEN
  INSERT INTO notification_consent_events(user_id,marketing) VALUES(NEW.user_id,NEW.marketing);
 END IF;
 RETURN NEW;
END $$;


CREATE TRIGGER bypass_generation BEFORE UPDATE ON bypass_accounts FOR EACH ROW EXECUTE FUNCTION bump_bypass_generation();

CREATE TRIGGER bypass_low_warning BEFORE UPDATE OF purchased_bytes ON bypass_accounts FOR EACH ROW EXECUTE FUNCTION bypass_warning_threshold();

CREATE TRIGGER notification_consent AFTER INSERT OR UPDATE ON notification_preferences FOR EACH ROW EXECUTE FUNCTION record_notification_consent();

CREATE TRIGGER payment_discount_consumed AFTER UPDATE OF status ON payments FOR EACH ROW EXECUTE FUNCTION consume_paid_discount();

CREATE TRIGGER payment_notification AFTER UPDATE ON payments FOR EACH ROW EXECUTE FUNCTION payment_fulfilled_notification();

CREATE TRIGGER users_bypass_sync AFTER UPDATE ON users FOR EACH ROW EXECUTE FUNCTION queue_bypass_sync();

CREATE TRIGGER users_primary_sync AFTER UPDATE ON users FOR EACH ROW EXECUTE FUNCTION queue_primary_sync();

CREATE TRIGGER users_vpn_sync AFTER UPDATE ON users FOR EACH ROW EXECUTE FUNCTION queue_vpn_sync();

ALTER TABLE ONLY admin_mfa
    ADD CONSTRAINT admin_mfa_admin_id_fkey FOREIGN KEY (admin_id) REFERENCES admin_users(id) ON DELETE CASCADE;

ALTER TABLE ONLY automation_executions
    ADD CONSTRAINT automation_executions_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES automation_rules(id) ON DELETE CASCADE;

ALTER TABLE ONLY automation_executions
    ADD CONSTRAINT automation_executions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY automation_pending
    ADD CONSTRAINT automation_pending_rule_id_fkey FOREIGN KEY (rule_id) REFERENCES automation_rules(id) ON DELETE CASCADE;

ALTER TABLE ONLY automation_pending
    ADD CONSTRAINT automation_pending_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY bypass_accounts
    ADD CONSTRAINT bypass_accounts_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY bypass_exhaustion_notifications
    ADD CONSTRAINT bypass_exhaustion_notifications_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY bypass_grants
    ADD CONSTRAINT bypass_grants_transaction_id_fkey FOREIGN KEY (transaction_id) REFERENCES payments(transaction_id);

ALTER TABLE ONLY bypass_grants
    ADD CONSTRAINT bypass_grants_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT;

ALTER TABLE ONLY checkout_attempts
    ADD CONSTRAINT checkout_attempts_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY combined_subscriptions
    ADD CONSTRAINT combined_subscriptions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY guide_images
    ADD CONSTRAINT guide_images_created_by_fkey FOREIGN KEY (created_by) REFERENCES admin_users(id) ON DELETE SET NULL;

ALTER TABLE ONLY initial_benefit_pending
    ADD CONSTRAINT initial_benefit_pending_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY mailing_deliveries
    ADD CONSTRAINT mailing_deliveries_mailing_id_fkey FOREIGN KEY (mailing_id) REFERENCES mailings(id) ON DELETE CASCADE;

ALTER TABLE ONLY mailing_deliveries
    ADD CONSTRAINT mailing_deliveries_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY notification_consent_events
    ADD CONSTRAINT notification_consent_events_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY notification_outbox
    ADD CONSTRAINT notification_outbox_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY notification_preferences
    ADD CONSTRAINT notification_preferences_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY subscription_aliases
    ADD CONSTRAINT subscription_aliases_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY support_internal_notes
    ADD CONSTRAINT support_internal_notes_admin_id_fkey FOREIGN KEY (admin_id) REFERENCES admin_users(id);

ALTER TABLE ONLY support_internal_notes
    ADD CONSTRAINT support_internal_notes_ticket_id_fkey FOREIGN KEY (ticket_id) REFERENCES tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY support_notifications
    ADD CONSTRAINT support_notifications_message_id_fkey FOREIGN KEY (message_id) REFERENCES ticket_messages(id) ON DELETE CASCADE;

ALTER TABLE ONLY support_notifications
    ADD CONSTRAINT support_notifications_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY support_read_cursors
    ADD CONSTRAINT support_read_cursors_ticket_id_fkey FOREIGN KEY (ticket_id) REFERENCES tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY support_upload_usage
    ADD CONSTRAINT support_upload_usage_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY tariff_squads
    ADD CONSTRAINT tariff_squads_tariff_id_fkey FOREIGN KEY (tariff_id) REFERENCES tariffs(id) ON DELETE CASCADE;

ALTER TABLE ONLY ticket_messages
    ADD CONSTRAINT ticket_messages_ticket_id_fkey FOREIGN KEY (ticket_id) REFERENCES tickets(id) ON DELETE CASCADE;

ALTER TABLE ONLY tickets
    ADD CONSTRAINT tickets_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_benefits
    ADD CONSTRAINT user_benefits_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_logs
    ADD CONSTRAINT user_logs_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY user_promocodes
    ADD CONSTRAINT user_promocodes_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY users
    ADD CONSTRAINT users_tariff_id_fkey FOREIGN KEY (tariff_id) REFERENCES tariffs(id) ON DELETE SET NULL;

ALTER TABLE ONLY vpn_reconcile
    ADD CONSTRAINT vpn_reconcile_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

ALTER TABLE ONLY vpn_sync_outbox
    ADD CONSTRAINT vpn_sync_outbox_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;

-- Initial catalog, notification scenarios and editable help content.
INSERT INTO automation_rules (id, name, condition_type, condition_value, action_type, action_value, notification_text, is_active, created_at) VALUES (1, 'Возврат неактивных пользователей (30 дней)', 'inactivity_days', 30, 'add_days', 3, '🎁 Мы скучали! Вам начислено 3 дня бесплатного премиум-доступа. Подключитесь прямо сейчас!', true, '2026-10-19 17:11:12.758291+00');



INSERT INTO bypass_config (id, enabled, squad_ids) VALUES (true, false, '[]');



INSERT INTO bypass_packages (id, name, traffic_bytes, price, is_active) VALUES ('10000000-0000-4000-8000-000000000010', '10 ГБ', 10000000000, 10.00, true);
INSERT INTO bypass_packages (id, name, traffic_bytes, price, is_active) VALUES ('10000000-0000-4000-8000-000000000050', '50 ГБ', 50000000000, 50.00, true);
INSERT INTO bypass_packages (id, name, traffic_bytes, price, is_active) VALUES ('10000000-0000-4000-8000-000000000100', '100 ГБ', 100000000000, 100.00, true);



INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('expiry_72h', true, 72, 'Подписка заканчивается {date} в {time}. Можно продлить заранее — оставшиеся дни сохранятся.', 'Продлить подписку', 'billing', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('expiry_24h', true, 24, 'Подписка закончится {date} в {time}. Продлите её, чтобы пользоваться VPN дальше.', 'Продлить подписку', 'billing', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('expiry_3h', true, 3, 'Подписка закончится {date} в {time}. Осталось меньше трёх часов.', 'Продлить подписку', 'billing', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('expired', true, 0, 'Подписка закончилась. Продлите её, чтобы восстановить доступ.', 'Продлить подписку', 'billing', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('trial_3h', true, 3, 'Пробный период заканчивается {date} в {time}. Если сервис вам подходит, выберите подписку.', 'Выбрать подписку', 'billing', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('trial_expired', true, 0, 'Пробный период закончился. Чтобы продолжить пользоваться сервисом, выберите подписку.', 'Выбрать подписку', 'billing', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('purchase_first', true, 0, 'Оплата получена. Подписка активна до {date}, {time}. Откройте инструкцию, чтобы подключить устройство.', 'Подключить устройство', 'setup', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('purchase_renewal', true, 0, 'Подписка продлена до {date}, {time}. Если она уже добавлена в VPN-приложение, добавлять её заново не нужно.', 'Открыть', 'home', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('purchase_device', true, 0, 'Оплата получена. Дополнительное устройство добавлено. Откройте инструкцию для подключения.', 'Подключить устройство', 'setup', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('purchase_traffic', true, 0, 'Оплата получена. Трафик для серверов «Обход» начислен. Обновите подписку в VPN-приложении, если список серверов не изменился.', 'Открыть', 'home', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('bypass_low', true, 0, 'В пакете для серверов «Обход» осталось {remaining_gb} ГБ. Можно добавить трафик заранее. Обычные серверы работают по основной подписке.', 'Добавить трафик', 'bypass', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('setup_help', true, 12, 'Нужна помощь с настройкой? В инструкции — установка приложения и добавление подписки. Если что-то не получается, напишите в поддержку.', 'Открыть инструкцию', 'setup', 1);
INSERT INTO notification_scenarios (id, enabled, hours, body, button, action, revision) VALUES ('winback', true, 168, 'Хотите вернуться? Посмотрите актуальные подписки в кабинете. Если нужна помощь, поддержка рядом.', 'Посмотреть подписки', 'billing', 1);



INSERT INTO settings (key, value) VALUES ('support_channel', 'web');
INSERT INTO settings (key, value) VALUES ('storage_backend', 'local');
INSERT INTO settings (key, value) VALUES ('faq_text', '<b>Как подключить VPN?</b>
Откройте раздел «Настройка» в личном кабинете или Mini App. Выберите устройство и приложение, установите его, добавьте подписку и включите VPN в приложении. Подробные инструкции доступны на отдельной странице «Инструкции».

<b>Чем подписка отличается от пакета трафика?</b>
Основная подписка даёт доступ к обычным серверам на выбранный срок и для указанного числа устройств. Пакет трафика — это дополнительные гигабайты для серверов с пометкой «Обход». Он приобретается отдельно и работает вместе с активной основной подпиской.

<b>Когда расходуется дополнительный трафик?</b>
Только при подключении к серверам с пометкой «Обход». Обычные серверы этот пакет не расходуют. Если гигабайты закончились, выберите обычный сервер или добавьте пакет трафика. Срок основной подписки от этого не меняется.

<b>Как добавить трафик для обхода?</b>
На главной странице кабинета нажмите «Добавить трафик», выберите пакет и оплатите заказ. Купленные пакеты складываются. Для подключения нужна действующая основная подписка.

<b>Что такое ссылка подключения?</b>
Это личная ссылка вашей подписки. Она добавляет настройки и список серверов в VPN-приложение. Для обычных серверов и серверов «Обход» используется одна ссылка. Копируйте её из своего кабинета и передавайте только на собственные устройства.

<b>Сколько устройств можно подключить?</b>
Число устройств указано в условиях тарифа до оплаты. Например, три устройства — это телефон, планшет и компьютер. Список подключений можно посмотреть в разделе устройств в кабинете.

<b>Как подключить другое устройство?</b>
На новом устройстве войдите в тот же аккаунт, откройте «Настройка» и добавьте подписку в VPN-приложение. Не создавайте второй аккаунт: подписка привязана к первому.

<b>Что будет при продлении подписки?</b>
Если подписка активна, новый срок добавляется к оставшемуся. Условия заказа, количество устройств и итоговая сумма показаны до оплаты. После продления обновите подписку в VPN-приложении, если изменения ещё не появились.

<b>Оплатил, но подписка не обновилась</b>
Вернитесь в кабинет и нажмите «Проверить оплату» в карточке счёта. Подтверждение может занять несколько минут. Если деньги списались, повторно не платите. Напишите в поддержку и приложите квитанцию без полных реквизитов карты.

<b>Можно входить через Telegram и по почте?</b>
Да. Чтобы оба способа открывали один аккаунт, свяжите Telegram и электронную почту в кабинете. Две отдельные регистрации до привязки могут содержать разные подписки и настройки.

<b>Почему какой-то сайт или приложение не открывается?</b>
Доступность зависит от вашей сети, выбранного сервера и правил самого сайта или приложения. Некоторые сервисы ограничивают подключения через VPN. Попробуйте другой обычный сервер. Если проблема осталась, сообщите поддержке устройство, VPN-приложение и название сервиса. Работа всех сайтов во всех сетях не гарантируется.

<b>Почему устройство появляется снова после отвязки?</b>
Устройства добавляются автоматически при подключении. Если устройство больше не должно подключаться, удалите подписку из VPN-приложения на нём. Уже загруженные настройки не отзываются простой заменой ссылки; при утечке доступа обратитесь в поддержку.

<b>Подписка активна, но VPN не работает</b>
Активная подписка не означает, что VPN включён. Откройте VPN-приложение, обновите подписку, выберите сервер и включите подключение. Если используете сервер «Обход», проверьте остаток дополнительного трафика. Если не помогло, напишите в поддержку.

<b>Как обратиться в поддержку?</b>
Откройте «Помощь» в кабинете или Mini App и нажмите «Написать в поддержку». Опишите проблему, укажите устройство и VPN-приложение. При необходимости приложите скриншот или видео. Ответ появится в том же чате; индикатор в разделе помощи покажет новые сообщения.');



INSERT INTO tariffs (id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order) VALUES ('00000000-0000-0000-0000-000000000001', 'Standard', 'Идеально для постоянного использования', 199, 30, 3, 50, true, 1);



SELECT pg_catalog.setval('automation_rules_id_seq', 1, true);
