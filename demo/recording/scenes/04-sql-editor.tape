# Look at the plan of a query and run it. The statement stays visible above the result.

Type "e"
Wait+Screen /templates/
Sleep 800ms
Ctrl+L
Type@40ms "SELECT status, count(*), sum(amount) AS total FROM public.orders GROUP BY status"
Sleep 800ms
Ctrl+X
Wait+Screen /cost=/
Sleep 1s
Type "a"
Wait+Screen /actual time/
Sleep 3s
Escape
Wait+Screen /templates/
Sleep 800ms
Ctrl+E
Wait+Screen /SQL Result/
Sleep 3s
Escape
Sleep 1s
