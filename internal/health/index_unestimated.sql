-- Btree indexes of user tables, of at least $1 bytes, that index_bloat.sql cannot estimate because none of their key
-- columns has a row in pg_stats. Either the role may not read those statistics (pg_stats shows a column only to a
-- role that may select it, and hides a table under row-level security), or the table was never analysed.
SELECT
    count(*) FILTER (WHERE NOT readable) AS unreadable,
    count(*) FILTER (WHERE readable) AS unanalysed,
    current_user::text AS role
FROM (
    SELECT bool_or(has_column_privilege(t.oid, a.attnum, 'SELECT')
        AND (NOT t.relrowsecurity OR NOT row_security_active(t.oid))) AS readable
    FROM pg_stat_user_indexes st
    JOIN pg_index x ON x.indexrelid = st.indexrelid
    JOIN pg_class ic ON ic.oid = x.indexrelid
    JOIN pg_am am ON am.oid = ic.relam
    JOIN pg_class t ON t.oid = x.indrelid
    JOIN pg_attribute a ON a.attrelid = x.indrelid AND a.attnum = ANY (x.indkey) AND a.attnum > 0
    WHERE am.amname = 'btree'
        AND pg_relation_size(x.indexrelid) >= $1::bigint
    GROUP BY x.indexrelid
    HAVING NOT bool_or(EXISTS (
        SELECT FROM pg_stats s WHERE s.schemaname = st.schemaname AND s.tablename = st.relname AND s.attname = a.attname))
) u
