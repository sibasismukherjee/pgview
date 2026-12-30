# Turn on audit mode, change rows, and show how to undo it on exit.
# This scene quits pgview, so it has to be the last one.

Ctrl+A
Sleep 1200ms
Enter
Wait+Screen /AUDIT/
Sleep 1500ms
Type "e"
Wait+Screen /templates/
Sleep 500ms
Ctrl+L
Type@40ms "UPDATE public.orders SET status = 'pending' WHERE status = 'failed'"
Sleep 800ms
Ctrl+E
Wait+Screen /● UPDATE/
Sleep 2500ms
Escape
Sleep 800ms
Type "q"
Wait+Screen /restore/
Sleep 4s
