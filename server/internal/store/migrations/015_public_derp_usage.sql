CREATE TABLE public_derp_usage_series (
    account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    device TEXT NOT NULL,
    node TEXT NOT NULL,
    boot TEXT NOT NULL,
    day INTEGER NOT NULL,
    bytes INTEGER NOT NULL,
    PRIMARY KEY (account, device, node, day, boot)
);
CREATE INDEX public_derp_usage_series_day ON public_derp_usage_series(day);

CREATE TABLE public_derp_usage_daily (
    node TEXT NOT NULL,
    account TEXT NOT NULL,
    day INTEGER NOT NULL,
    bytes INTEGER NOT NULL,
    PRIMARY KEY (day, node, account)
);
CREATE INDEX public_derp_usage_daily_account ON public_derp_usage_daily(account);
CREATE INDEX relay_usage_daily_day ON relay_usage_daily(day);

CREATE TRIGGER anonymize_public_derp_usage BEFORE DELETE ON accounts
BEGIN
    INSERT INTO public_derp_usage_daily(node,account,day,bytes)
        SELECT node,'',day,bytes FROM public_derp_usage_daily WHERE account=OLD.id
        ON CONFLICT(day,node,account) DO UPDATE SET bytes=bytes+min(excluded.bytes,9223372036854775807-bytes);
    DELETE FROM public_derp_usage_daily WHERE account=OLD.id;
END;
