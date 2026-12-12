-- The narrower constraint cannot be restored while digest rules exist.
DELETE FROM delivery_rules WHERE trigger_type = 'digest';

ALTER TABLE delivery_rules
    DROP CONSTRAINT IF EXISTS delivery_rules_trigger_type_check;

ALTER TABLE delivery_rules
    ADD CONSTRAINT delivery_rules_trigger_type_check
    CHECK (trigger_type IN ('new_album', 'new_files', 'scheduled'));
