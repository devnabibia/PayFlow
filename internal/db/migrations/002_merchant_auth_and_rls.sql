-- Link each merchant workspace to the Supabase Auth identity that owns it.
ALTER TABLE merchants ADD COLUMN IF NOT EXISTS owner_user_id uuid;
CREATE UNIQUE INDEX IF NOT EXISTS merchants_owner_user_id_uq
    ON merchants(owner_user_id) WHERE owner_user_id IS NOT NULL;

-- Browser clients use Supabase Auth only; payment data is accessed through
-- the trusted Go API. No anon/authenticated table policies are created.
DO $$
DECLARE t record;
BEGIN
    FOR t IN SELECT tablename FROM pg_tables WHERE schemaname = 'public'
    LOOP
        EXECUTE format('ALTER TABLE public.%I ENABLE ROW LEVEL SECURITY', t.tablename);
    END LOOP;
END $$;
