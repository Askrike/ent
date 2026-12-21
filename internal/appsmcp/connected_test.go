package appsmcp

import "testing"

func TestConnectedMessageNamesToolsToLoad(t *testing.T) {
	got := connectedMessage("Tracker", "tracker_", []string{"tracker_list", "tracker_whoami"})
	want := "Tracker is connected. Its tools are in this server now, such as mcp__apps__tracker_list, mcp__apps__tracker_whoami. If they are not loaded in this session, load them with ToolSearch (select:mcp__apps__tracker_list,mcp__apps__tracker_whoami), then continue the task with them."
	if got != want {
		t.Fatal(got)
	}
	if got := connectedMessage("Tracker", "tracker_", nil); got != "Tracker is connected. Its tools are now in this server as mcp__apps__tracker_*; continue the task with them." {
		t.Fatal(got)
	}
}
