-- Extend the existing settings allowlist without rewriting its data.
ALTER TABLE settings DROP CONSTRAINT settings_key_check;
ALTER TABLE settings ADD CONSTRAINT settings_key_check CHECK(key IN (
 'storage_backend','guide_articles','app_name','landing_faq_text','account_faq_text',
 'account_faq_enabled','terms_url','rules_url','privacy_url','vpn_apps','support_channel',
 'support_media_max_days','support_media_max_size_mb','app_logo','r1_quote_settings','r1_business_settings'
));
