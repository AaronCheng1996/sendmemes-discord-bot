ALTER TABLE delivery_rules DROP CONSTRAINT IF EXISTS delivery_rules_send_mode_check;

ALTER TABLE delivery_rules DROP COLUMN IF EXISTS send_mode;
