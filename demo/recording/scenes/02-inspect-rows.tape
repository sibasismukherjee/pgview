# Find a table, look at NULL (∅) and empty ('') values, filter and sort
# the rows, and copy a field of one row.

Type "/"
Sleep 600ms
Type "public.orders"
Sleep 1200ms
Enter
Wait+Screen /Awaiting customs/
Sleep 2500ms

Type "/"
Sleep 600ms
Type "status=failed"
Sleep 500ms
Enter
Wait+Screen /3 rows/
Sleep 1500ms

Right@400ms 2
Sleep 500ms
Type "s"
Wait+Screen /Sorted by/
Sleep 2s

Type "f"
Wait+Screen /copy field/
Sleep 1s
Down@400ms 3
Sleep 600ms
Type "y"
Wait+Screen /Copied: failed/
Sleep 1500ms
Escape
Sleep 700ms
Escape
Wait+Screen /daily_order_summary/
Sleep 1s
