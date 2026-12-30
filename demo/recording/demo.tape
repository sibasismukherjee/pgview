# Records assets/demo.gif. Run it with: bash demo/recording/record.sh
#
# Every scene is a file in scenes/. All but the first start on the table list, and
# all but the last end there, so scenes in between can be changed on their own.
# Scenes wait for the expected screen: if pgview changes, the recording stops
# with an error.

Output demo.gif

Require pgview

Set Shell       "bash"
Set FontSize    13
Set Width       1200
Set Height      600
Set Theme       "TokyoNight"
Set Padding     16
Set TypingSpeed 80ms
Set WaitTimeout 15s

Source scenes/01-connect.tape
Source scenes/02-inspect-rows.tape
Source scenes/03-schema-browser.tape
Source scenes/04-sql-editor.tape
Source scenes/05-audit.tape
