-- Promote the formerly shared device baseline into the tariff's own terms.
-- Existing tariffs inherit the value they currently share, so their terms do
-- not change as part of this migration.
UPDATE tariffs t
SET included_devices = p.included_devices
FROM product_policy p
WHERE p.singleton AND t.policy_id = p.id
  AND t.included_devices IS DISTINCT FROM p.included_devices;

ALTER TABLE tariffs DROP CONSTRAINT tariffs_included_devices_check;
ALTER TABLE tariffs ADD CONSTRAINT tariffs_included_devices_check
  CHECK (included_devices BETWEEN 3 AND 10);

ALTER TABLE access_periods DROP CONSTRAINT access_periods_base_devices_check;
ALTER TABLE access_periods ADD CONSTRAINT access_periods_base_devices_check
  CHECK (base_devices BETWEEN 3 AND 10);
