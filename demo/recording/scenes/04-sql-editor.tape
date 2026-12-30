# Run a query. The statement stays visible above the result.

Type "e"
Wait+Screen /templates/
Sleep 800ms
Ctrl+L
Type@40ms "SELECT status, count(*), sum(amount) AS total FROM public.orders GROUP BY status"
Sleep 800ms
Ctrl+E
Wait+Screen /SQL Result/
Sleep 3s
Escape
Sleep 1s
