$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Windows.Forms,System.Drawing
Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class EchoCastTrayWin32 {
    [DllImport("user32.dll")]
    public static extern bool SetForegroundWindow(IntPtr hWnd);
}
"@
$tray = New-Object System.Windows.Forms.NotifyIcon
$tray.Icon = [System.Drawing.SystemIcons]::Application
$tray.Text = 'EchoCast'
$menu = New-Object System.Windows.Forms.ContextMenuStrip
$write = { param($action) [Console]::Out.WriteLine($action); [Console]::Out.Flush() }
$open = $menu.Items.Add('打开控制台')
$open.Add_Click({ & $write 'open' })
$count = $menu.Items.Add('录制中: 0')
$count.Enabled = $false
$folder = $menu.Items.Add('打开录制目录')
$folder.Add_Click({ & $write 'folder' })
$quit = $menu.Items.Add('安全停止并退出')
$quit.Add_Click({ & $write 'quit' })
$menu.Add_Opening({
    try { [void][EchoCastTrayWin32]::SetForegroundWindow($menu.Handle) } catch { }
})
$tray.ContextMenuStrip = $menu
$tray.Add_MouseClick({
    param($sender, $e)
    if ($e.Button -eq [System.Windows.Forms.MouseButtons]::Left) {
        & $write 'open'
    }
})
$tray.Visible = $true
$script:inputReader = [System.IO.StreamReader]::new([Console]::OpenStandardInput())
$script:read = $script:inputReader.ReadLineAsync()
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
    $script:read = $script:inputReader.ReadLineAsync()
    try {
        $state = ConvertFrom-Json -InputObject $line
        $count.Text = '录制中: ' + $state.count
        if ($state.notice) { $tray.ShowBalloonTip(4000,'EchoCast',$state.notice,[System.Windows.Forms.ToolTipIcon]::Info) }
    } catch { }
})
$timer.Start()
& $write 'ready'
try { [System.Windows.Forms.Application]::Run() } finally { $tray.Dispose(); $timer.Dispose() }
