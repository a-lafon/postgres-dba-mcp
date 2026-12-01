-- Resolves every referenced function name the way the server would, then keeps
-- the ones that PostgreSQL does not ship and that are declared VOLATILE or
-- SECURITY DEFINER, and every one a denied name written as a field reaches. $1
-- holds the schema of each reference ('' when the call is unqualified), $2 the
-- matching name, $3 whether the name is written as a field, (expr).name or
-- alias.name, and $4 whether the name rules deny it. 16384 is
-- FirstNormalObjectId: below it the function is built in, builtinDeny and
-- catalog_volatile.txt already classify it, and none is SECURITY DEFINER.
WITH ref AS (
    SELECT ord, schema, name, implicit, denied
      FROM unnest($1::text[], $2::text[], $3::bool[], $4::bool[])
           WITH ORDINALITY AS r(schema, name, implicit, denied, ord)
),
visible AS (
    SELECT nspname FROM unnest(current_schemas(true)) AS s(nspname)
),
-- Every function the call can reach: an unqualified name is looked up in each
-- schema of the search path, not only in the first one holding it. Which
-- overload the server picks follows from the argument types, which this query
-- does not know, so a name counts as soon as one reachable candidate is
-- volatile or SECURITY DEFINER: an earlier schema does not hide a later one it
-- does not shadow. A name written as a field passes one value, so only a
-- function callable with one argument counts for it; a VARIADIC parameter
-- takes at least one value, so pronargs covers it.
cand AS (
    SELECT r.ord, r.denied, p.oid, p.provolatile, p.prosecdef
      FROM ref r
      JOIN pg_proc p ON p.proname = r.name
      JOIN pg_namespace n ON n.oid = p.pronamespace
      LEFT JOIN visible v ON v.nspname = n.nspname
     WHERE ((r.schema <> '' AND n.nspname = r.schema)
         OR (r.schema = '' AND v.nspname IS NOT NULL))
       AND (NOT r.implicit OR (p.pronargs >= 1 AND p.pronargs - p.pronargdefaults <= 1))
)
SELECT DISTINCT c.ord, coalesce(e.extname, ''),
       c.oid >= 16384 AND c.provolatile = 'v', c.oid >= 16384 AND c.prosecdef, c.denied
  FROM cand c
  LEFT JOIN pg_depend d
         ON d.classid = 'pg_proc'::regclass AND d.objid = c.oid AND d.deptype = 'e'
  LEFT JOIN pg_extension e ON e.oid = d.refobjid
 WHERE c.denied OR (c.oid >= 16384 AND (c.provolatile = 'v' OR c.prosecdef))
