DROP TRIGGER IF EXISTS companies_domain_free ON companies;
DROP FUNCTION IF EXISTS company_domain_primary_free();
DROP TRIGGER IF EXISTS company_domains_free ON company_domains;
DROP FUNCTION IF EXISTS company_domain_extra_free();
DROP FUNCTION IF EXISTS company_domain_lock(uuid, text);
DROP TABLE IF EXISTS company_domains;
