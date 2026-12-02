$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms,System.Drawing
$tray = New-Object System.Windows.Forms.NotifyIcon
$tray.Icon = [System.Drawing.SystemIcons]::Application
$tray.Text = 'EchoCast'
$menu = New-Object System.Windows.Forms.ContextMenuStrip
$write = { param($action) [Console]::Out.WriteLine($action); [Console]::Out.Flush() }
$open = $menu.Items.Add('Open Web Console')
$open.Add_Click({ & $write 'open' })
$count = $menu.Items.Add('Active recordings: 0')
$count.Enabled = $false
$folder = $menu.Items.Add('Open Recording Folder')
$folder.Add_Click({ & $write 'folder' })
$quit = $menu.Items.Add('Safe Stop && Quit')
$quit.Add_Click({ & $write 'quit' })
$tray.ContextMenuStrip = $menu
$tray.Visible = $true
$script:read = [Console]::In.ReadLineAsync()
$timer = New-Object System.Windows.Forms.Timer
$timer.Interval = 200
$timer.Add_Tick({
    if (!$script:read.IsCompleted) { return }
    $line = $script:read.GetAwaiter().GetResult()
    if ($null -eq $line) {
        $timer.Stop()
        $tray.Visible = $false
        [System.Windows.Forms.Application]::Exit()
        return
    }
    $script:read = [Console]::In.ReadLineAsync()
    try {
        $state = ConvertFrom-Json -InputObject $line
        $count.Text = 'Active recordings: ' + $state.count
        if ($state.notice) { $tray.ShowBalloonTip(4000,'EchoCast',$state.notice,[System.Windows.Forms.ToolTipIcon]::Info) }
    } catch { }
})
$timer.Start()
& $write 'ready'
try { [System.Windows.Forms.Application]::Run() } finally { $tray.Dispose(); $timer.Dispose() }
