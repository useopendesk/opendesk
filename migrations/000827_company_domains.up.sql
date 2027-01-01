-- Extra domains of a company, beside its primary one (companies.domain). A domain belongs to one
-- company in a workspace, whether it is a primary or an extra: the triggers below hold that for
-- every writer, with the unique violation two primaries get.
CREATE TABLE company_domains (
    workspace_id uuid NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    company_id   uuid NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    domain       citext NOT NULL CHECK (domain <> ''),
    position     smallint NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, domain)
);
CREATE INDEX company_domains_company_idx ON company_domains (company_id);

-- Writers of one domain take turns until their transaction ends. One that sets several takes the
-- locks in the domains' order first, so two of them never wait for each other.
CREATE FUNCTION company_domain_lock(ws uuid, d text) RETURNS void LANGUAGE sql AS $$
    SELECT pg_advisory_xact_lock(hashtextextended('company-domain:' || ws::text || ':' || lower(d), 0));
$$;

CREATE FUNCTION company_domain_extra_free() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM company_domain_lock(NEW.workspace_id, NEW.domain::text);
    IF EXISTS (SELECT 1 FROM companies WHERE workspace_id = NEW.workspace_id AND domain <> '' AND domain = NEW.domain) THEN
        RAISE EXCEPTION 'this domain belongs to a company already' USING ERRCODE = '23505', CONSTRAINT = 'companies_ws_domain_uq';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER company_domains_free BEFORE INSERT OR UPDATE OF domain ON company_domains
    FOR EACH ROW EXECUTE FUNCTION company_domain_extra_free();

CREATE FUNCTION company_domain_primary_free() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.domain = '' THEN
        RETURN NEW;
    END IF;
    PERFORM company_domain_lock(NEW.workspace_id, NEW.domain::text);
    IF EXISTS (SELECT 1 FROM company_domains WHERE workspace_id = NEW.workspace_id AND domain = NEW.domain) THEN
        RAISE EXCEPTION 'this domain belongs to a company already' USING ERRCODE = '23505', CONSTRAINT = 'companies_ws_domain_uq';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER companies_domain_free BEFORE INSERT OR UPDATE OF domain ON companies
    FOR EACH ROW EXECUTE FUNCTION company_domain_primary_free();
