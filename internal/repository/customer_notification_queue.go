package repository

import "context"

// Only the currently relevant reminder is queued. Old thresholds are never
// replayed after downtime. Unique cycle keys also work across worker replicas.
func (r *Repository) QueueCustomerNotifications(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `WITH candidates AS (
 SELECT u.id,u.expire_at,chosen.kind,NULL::bigint AS quota,
  'subscription:'||u.id||':'||u.expire_at::text||':'||chosen.kind AS event_key
 FROM users u
 CROSS JOIN LATERAL (SELECT EXISTS(SELECT 1 FROM payments p WHERE p.user_id=u.id AND p.status='fulfilled'
 AND p.target_tariff<>'buy_device' AND p.target_tariff NOT LIKE 'bypass:%') AS paid) paid
 CROSS JOIN LATERAL (
 SELECT s.id AS kind FROM notification_scenarios s WHERE s.enabled AND (
  (paid.paid AND s.id IN ('expiry_72h','expiry_24h','expiry_3h') AND u.expire_at>NOW() AND u.expire_at<=NOW()+s.hours*INTERVAL '1 hour') OR
  (NOT paid.paid AND s.id='trial_3h' AND u.expire_at>NOW() AND u.expire_at<=NOW()+s.hours*INTERVAL '1 hour') OR
  (s.id=CASE WHEN paid.paid THEN 'expired' ELSE 'trial_expired' END AND u.expire_at<=NOW() AND u.expire_at>NOW()-INTERVAL '24 hours')
 ) ORDER BY s.hours ASC LIMIT 1) chosen
 WHERE u.is_active AND u.expire_at>NOW()-INTERVAL '24 hours'
 AND u.expire_at<=NOW()+(SELECT MAX(hours) FROM notification_scenarios WHERE id IN ('expiry_72h','expiry_24h','expiry_3h','trial_3h'))*INTERVAL '1 hour'
 AND NOT EXISTS(SELECT 1 FROM payments p WHERE p.user_id=u.id AND p.status='fulfilled'
 AND p.target_tariff<>'buy_device' AND p.target_tariff NOT LIKE 'bypass:%'
 AND COALESCE(p.paid_at,p.created_at)>NOW()-INTERVAL '1 hour')
 UNION ALL
 SELECT a.user_id,u.expire_at,'bypass_low',a.purchased_bytes,'traffic-low:'||a.user_id||':'||a.purchased_bytes
 FROM bypass_accounts a JOIN users u ON u.id=a.user_id JOIN bypass_config bc ON bc.id=TRUE AND bc.enabled
 JOIN notification_scenarios s ON s.id='bypass_low' AND s.enabled
 WHERE u.is_active AND u.expire_at>NOW() AND a.purchased_bytes>0 AND a.observed_bytes<a.purchased_bytes
 AND a.purchased_bytes-a.observed_bytes<=a.low_warning_bytes
 UNION ALL
 SELECT u.id,u.expire_at,'winback',NULL,'winback:'||u.id||':'||u.expire_at::text
 FROM users u JOIN notification_preferences p ON p.user_id=u.id AND p.marketing AND p.marketing_consent_at IS NOT NULL
 JOIN notification_scenarios s ON s.id='winback' AND s.enabled
 WHERE u.is_active AND u.expire_at<=NOW()-s.hours*INTERVAL '1 hour' AND u.expire_at>NOW()-(s.hours+168)*INTERVAL '1 hour'
 UNION ALL
 SELECT u.id,u.expire_at,'setup_help',NULL,'setup-help:'||u.id
 FROM users u JOIN notification_scenarios s ON s.id='setup_help' AND s.enabled
 WHERE u.is_active AND u.expire_at>NOW() AND NOT COALESCE(u.onboarding_completed,FALSE)
 AND EXISTS(SELECT 1 FROM payments p WHERE p.user_id=u.id AND p.status='fulfilled' AND p.target_tariff<>'buy_device'
 AND p.target_tariff NOT LIKE 'bypass:%' AND p.created_at<=NOW()-s.hours*INTERVAL '1 hour' AND p.created_at>NOW()-(s.hours+24)*INTERVAL '1 hour')
 ) INSERT INTO notification_outbox(event_key,user_id,body,kind,expected_expiry,quota_bytes)
 SELECT c.event_key,c.id,'',c.kind,c.expire_at,c.quota FROM candidates c
 WHERE NOT EXISTS(SELECT 1 FROM notification_outbox n WHERE n.event_key=c.event_key)
 ORDER BY c.event_key LIMIT 500 ON CONFLICT DO NOTHING`)
	return err
}
