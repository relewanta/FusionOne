-- Preserve the existing collection in both locations, then let each evolve
-- independently. Re-running never overwrites a separately edited collection.
INSERT INTO settings(key,value)
SELECT 'landing_faq_text', COALESCE((SELECT value FROM settings WHERE key='faq_text'),'')
ON CONFLICT(key) DO NOTHING;
INSERT INTO settings(key,value)
SELECT 'account_faq_text', COALESCE((SELECT value FROM settings WHERE key='faq_text'),'')
ON CONFLICT(key) DO NOTHING;
INSERT INTO settings(key,value) VALUES('account_faq_enabled','true')
ON CONFLICT(key) DO NOTHING;
DELETE FROM settings WHERE key='faq_text';
