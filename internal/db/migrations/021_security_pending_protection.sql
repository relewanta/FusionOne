-- Emergency local denial is visible and never presented as off-node proof.
ALTER TABLE security_restrictions ADD COLUMN protection_state text NOT NULL DEFAULT 'confirmed' CHECK(protection_state IN ('pending','confirmed'));
