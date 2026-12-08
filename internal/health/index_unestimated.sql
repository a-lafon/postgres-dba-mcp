-- Btree indexes of user tables, of at least $1 bytes, that index_bloat.sql leaves out because a key column has no
-- row in pg_stats. Either the role may not read that column's statistics (pg_stats shows a column only to a role
-- that may select it, and hides a table under row-level security), or the table has no statistics for it. An index
-- with an expression in its keys is counted apart: its width is not in pg_stats of the table.
SELECT
    count(*) FILTER (WHERE NOT readable) AS unreadable,
    count(*) FILTER (WHERE readable) AS unanalysed,
    current_user::text AS role,
    (SELECT count(*)
     FROM pg_stat_user_indexes st
     JOIN pg_index x ON x.indexrelid = st.indexrelid
     JOIN pg_class ic ON ic.oid = x.indexrelid
     JOIN pg_am am ON am.oid = ic.relam
     WHERE am.amname = 'btree' AND x.indexprs IS NOT NULL
         AND pg_relation_size(x.indexrelid) >= $1::bigint) AS expression
FROM (
    SELECT bool_and(has_column_privilege(t.oid, a.attnum, 'SELECT')
        AND (NOT t.relrowsecurity OR NOT row_security_active(t.oid))) AS readable
    FROM pg_stat_user_indexes st
    JOIN pg_index x ON x.indexrelid = st.indexrelid
    JOIN pg_class ic ON ic.oid = x.indexrelid
    JOIN pg_am am ON am.oid = ic.relam
    JOIN pg_class t ON t.oid = x.indrelid
    JOIN pg_attribute a ON a.attrelid = x.indrelid AND a.attnum = ANY (x.indkey) AND a.attnum > 0
    WHERE am.amname = 'btree' AND x.indexprs IS NULL
        AND pg_relation_size(x.indexrelid) >= $1::bigint
    GROUP BY x.indexrelid
    HAVING NOT bool_and(EXISTS (
        SELECT FROM pg_stats s WHERE s.schemaname = st.schemaname AND s.tablename = st.relname AND s.attname = a.attname))
) u
