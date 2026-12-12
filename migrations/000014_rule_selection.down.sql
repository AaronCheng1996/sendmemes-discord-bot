ALTER TABLE delivery_rules DROP CONSTRAINT IF EXISTS delivery_rules_selection_check;

ALTER TABLE delivery_rules DROP COLUMN IF EXISTS selection;
