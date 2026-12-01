-- Sequences the role may not read, which sequences.sql cannot tell from the never used ones: pg_sequences hides
-- last_value under the same privilege test. has_sequence_privilege raises an error on any other relation, and
-- only a CASE keeps the planner from calling it before the relkind test.
SELECT
    count(*) FILTER (WHERE CASE WHEN c.relkind = 'S' THEN NOT has_sequence_privilege(c.oid, 'SELECT,USAGE') END) AS unreadable,
    current_user::text AS role
FROM pg_class c
WHERE NOT pg_is_other_temp_schema(c.relnamespace)
