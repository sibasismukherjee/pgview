# Pick a saved connection and enter the password.
# The connections are created in the Dockerfile.

Type "pgview"
Enter
Wait+Screen /staging/
Sleep 1500ms
Down
Sleep 500ms
Down
Sleep 500ms
Up 2
Sleep 700ms
Enter
Wait+Screen /password for/
Sleep 500ms
Type "demo"
Enter
Wait+Screen /daily_order_summary/
Sleep 1500ms

# The statistics at the top follow the selected table. This ends on
# public.orders, which the later scenes use.
Down@500ms 5
Sleep 1500ms
