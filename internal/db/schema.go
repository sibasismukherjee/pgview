package db

import "fmt"

// SchemaIndexes returns index metadata for the given table.
// Columns: index_name, is_unique, is_primary, method, definition.
func (c *Client) SchemaIndexes(schema, table string) (*QueryResult, error) {
	sql := fmt.Sprintf(`
		SELECT
			i.relname                                                    AS index_name,
			CASE WHEN ix.indisunique  THEN 'YES' ELSE 'NO' END          AS is_unique,
			CASE WHEN ix.indisprimary THEN 'YES' ELSE 'NO' END          AS is_primary,
			am.amname                                                    AS method,
			pg_get_indexdef(ix.indexrelid)                               AS definition
		FROM pg_index ix
		JOIN pg_class     t  ON t.oid  = ix.indrelid
		JOIN pg_class     i  ON i.oid  = ix.indexrelid
		JOIN pg_namespace n  ON n.oid  = t.relnamespace
		JOIN pg_am        am ON am.oid = i.relam
		WHERE n.nspname = %s AND t.relname = %s
		ORDER BY ix.indisprimary DESC, ix.indisunique DESC, i.relname
	`, literal(schema), literal(table))
	return c.Query(sql)
}

// SchemaConstraints returns constraint metadata for the given table.
// Columns: constraint_name, type, definition.
func (c *Client) SchemaConstraints(schema, table string) (*QueryResult, error) {
	sql := fmt.Sprintf(`
		SELECT
			c.conname AS constraint_name,
			CASE c.contype
				WHEN 'p' THEN 'PRIMARY KEY'
				WHEN 'f' THEN 'FOREIGN KEY'
				WHEN 'u' THEN 'UNIQUE'
				WHEN 'c' THEN 'CHECK'
				WHEN 'x' THEN 'EXCLUDE'
				WHEN 'n' THEN 'NOT NULL'
				ELSE c.contype::text
			END AS type,
			pg_get_constraintdef(c.oid, true) AS definition
		FROM pg_constraint c
		JOIN pg_class     t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = %s AND t.relname = %s
		ORDER BY
			CASE c.contype WHEN 'p' THEN 0 WHEN 'u' THEN 1 WHEN 'f' THEN 2 ELSE 3 END,
			c.conname
	`, literal(schema), literal(table))
	return c.Query(sql)
}

// SchemaDDLCols returns column definitions using pg_catalog type resolution,
// giving accurate type names (e.g. "character varying(255)", "integer[]").
// Columns: column_name, data_type, not_null (bool), column_default, identity
// (ALWAYS, BY DEFAULT, or empty), generated (STORED, VIRTUAL, or empty),
// collation (only if it is not the default of the type).
func (c *Client) SchemaDDLCols(schema, table string) (*QueryResult, error) {
	// attidentity and attgenerated do not exist on older servers, so they are
	// read through jsonb.
	return c.Query(fmt.Sprintf(`
		SELECT
			a.attname                                                       AS column_name,
			pg_catalog.format_type(a.atttypid, a.atttypmod)                AS data_type,
			a.attnotnull                                                    AS not_null,
			COALESCE(pg_get_expr(d.adbin, d.adrelid), '')                  AS column_default,
			CASE to_jsonb(a)->>'attidentity' WHEN 'a' THEN 'ALWAYS' WHEN 'd' THEN 'BY DEFAULT' ELSE '' END AS identity,
			CASE to_jsonb(a)->>'attgenerated' WHEN 's' THEN 'STORED' WHEN 'v' THEN 'VIRTUAL' ELSE '' END AS generated,
			CASE WHEN a.attcollation <> 0 AND a.attcollation <> t.typcollation
				THEN quote_ident(cn.nspname) || '.' || quote_ident(co.collname) ELSE '' END AS collation
		FROM pg_catalog.pg_attribute a
		JOIN pg_catalog.pg_class     c ON c.oid = a.attrelid
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_catalog.pg_type      t ON t.oid = a.atttypid
		LEFT JOIN pg_catalog.pg_collation co ON co.oid = a.attcollation
		LEFT JOIN pg_catalog.pg_namespace cn ON cn.oid = co.collnamespace
		LEFT JOIN pg_catalog.pg_attrdef d
			ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE n.nspname = %s
		  AND c.relname = %s
		  AND a.attnum > 0
		  AND NOT a.attisdropped
		ORDER BY a.attnum
	`, literal(schema), literal(table)))
}

// SchemaDDLTable returns what the DDL of a table needs besides its columns, in
// one row. Columns: kind (relkind), view_definition, partition_key,
// partition_of (parent table), partition_bound, inherits (parent tables),
// persistence (relpersistence), sequences (CREATE SEQUENCE statements that the
// defaults need, one per line), sequence_owners (ALTER SEQUENCE statements that
// tie them to their column, one per line).
func (c *Client) SchemaDDLTable(schema, table string) (*QueryResult, error) {
	return c.Query(fmt.Sprintf(`
		SELECT c.relkind,
			CASE WHEN c.relkind IN ('v', 'm') THEN pg_get_viewdef(c.oid, true) ELSE '' END,
			COALESCE(pg_get_partkeydef(c.oid), ''),
			CASE WHEN c.relispartition THEN p.parents ELSE '' END,
			CASE WHEN c.relispartition THEN pg_get_expr(c.relpartbound, c.oid) ELSE '' END,
			CASE WHEN c.relispartition THEN '' ELSE COALESCE(p.parents, '') END,
			c.relpersistence,
			COALESCE((SELECT string_agg(format('CREATE SEQUENCE IF NOT EXISTS %%I.%%I;', sn.nspname, sc.relname), E'\n' ORDER BY sn.nspname, sc.relname)
				FROM pg_attrdef ad
				JOIN pg_depend dep ON dep.classid = 'pg_attrdef'::regclass AND dep.objid = ad.oid AND dep.refclassid = 'pg_class'::regclass
				JOIN pg_class sc ON sc.oid = dep.refobjid AND sc.relkind = 'S'
				JOIN pg_namespace sn ON sn.oid = sc.relnamespace
				WHERE ad.adrelid = c.oid), ''),
			COALESCE((SELECT string_agg(format('ALTER SEQUENCE %%I.%%I OWNED BY %%I.%%I.%%I;', sn.nspname, sc.relname, n.nspname, c.relname, a.attname),
					E'\n' ORDER BY sn.nspname, sc.relname)
				FROM pg_depend dep
				JOIN pg_class sc ON sc.oid = dep.objid AND sc.relkind = 'S'
				JOIN pg_namespace sn ON sn.oid = sc.relnamespace
				JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = dep.refobjsubid
				WHERE dep.classid = 'pg_class'::regclass AND dep.refclassid = 'pg_class'::regclass
					AND dep.refobjid = c.oid AND dep.deptype = 'a'), '')
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN LATERAL (
			SELECT string_agg(format('%%I.%%I', pn.nspname, pc.relname), ', ' ORDER BY i.inhseqno) AS parents
			FROM pg_inherits i
			JOIN pg_class pc ON pc.oid = i.inhparent
			JOIN pg_namespace pn ON pn.oid = pc.relnamespace
			WHERE i.inhrelid = c.oid) p ON true
		WHERE n.nspname = %s AND c.relname = %s
	`, literal(schema), literal(table)))
}
