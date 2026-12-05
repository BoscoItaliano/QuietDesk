ALTER TABLE public_derp_usage_series ADD COLUMN direct INTEGER NOT NULL DEFAULT 0;
ALTER TABLE public_derp_usage_daily ADD COLUMN direct INTEGER NOT NULL DEFAULT 0;

DROP TRIGGER anonymize_public_derp_usage;
CREATE TRIGGER anonymize_public_derp_usage BEFORE DELETE ON accounts
BEGIN
    INSERT INTO public_derp_usage_daily(node,account,day,bytes,direct)
        SELECT node,'',day,bytes,direct FROM public_derp_usage_daily WHERE account=OLD.id
        ON CONFLICT(day,node,account) DO UPDATE SET bytes=bytes+min(excluded.bytes,9223372036854775807-bytes),
            direct=direct+min(excluded.direct,9223372036854775807-direct);
    DELETE FROM public_derp_usage_daily WHERE account=OLD.id;
END;
