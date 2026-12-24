# Single-line synthetic input only. Caller selects an empty conversation first.
function Test-ReviewReady($focus,$front,$idle,$same,$exact,$enabled,$clear) {
    return ($focus -and $front -and $idle -and $same -and $exact -and $enabled -and $clear)
}
function Send-SyntheticReviewEnter([string]$Message,[IntPtr]$Window) {
    if ($Message -cnotmatch '^SYNTHETIC: ' -or $Message -match '[\x00-\x1f]' -or $Window -eq 0) { throw 'invalid input' }
    Add-Type -AssemblyName UIAutomationClient
    Add-Type -AssemblyName UIAutomationTypes
    Add-Type -AssemblyName System.Windows.Forms
    if (-not ('ReviewKeys' -as [type])) {
        Add-Type -TypeDefinition @"
using System;
using System.Runtime.InteropServices;
public static class ReviewKeys {
    [StructLayout(LayoutKind.Sequential)] struct Input { public uint Size, Tick; }
    [StructLayout(LayoutKind.Sequential)] struct Gui {
        public int Size, Flags;
        public IntPtr Active, Focus, Capture, Menu, Move, Caret;
        public int Left,Top,Right,Bottom;
    }
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] static extern bool GetLastInputInfo(ref Input i);
    [DllImport("user32.dll")] static extern bool GetGUIThreadInfo(uint id, ref Gui g);
    [DllImport("user32.dll")] static extern short GetAsyncKeyState(int v);
    [DllImport("imm32.dll")] static extern IntPtr ImmGetContext(IntPtr h);
    [DllImport("imm32.dll")] static extern bool ImmReleaseContext(IntPtr h, IntPtr c);
    [DllImport("imm32.dll")] static extern int ImmGetCompositionStringW(IntPtr c,uint n,IntPtr p,uint size);
    public static uint Tick() {
        Input i=new Input(); i.Size=8;
        if(!GetLastInputInfo(ref i)) throw new Exception("input unavailable");
        return i.Tick;
    }
    public static bool Clear(IntPtr h, uint baseline, bool direct) {
        Gui g=new Gui(); g.Size=Marshal.SizeOf(typeof(Gui));
        if(!GetGUIThreadInfo(0,ref g)||g.Active!=h||g.Focus==IntPtr.Zero||g.Menu!=IntPtr.Zero)return false;
        foreach(int k in new int[]{1,2,13,16,17,18,91,92,229})if(GetAsyncKeyState(k)<0)return false;
        IntPtr c=ImmGetContext(g.Focus);
        // Cross-process IME context can be inaccessible. Only accept a direct
        // value written to a verified blank editor with no physical input.
        if(c==IntPtr.Zero)return direct && Tick()==baseline && GetForegroundWindow()==h;
        try { int n=ImmGetCompositionStringW(c,8,IntPtr.Zero,0);return n==0||n==-1; }
        finally { ImmReleaseContext(g.Focus,c); }
    }
}
"@
    }
    if (@(Get-Process Gemini | Where-Object MainWindowHandle -eq $Window).Count -ne 1 -or
        (Get-Process LogonUI -ErrorAction SilentlyContinue)) { throw 'wrong window' }
    $app=[Windows.Automation.AutomationElement]::FromHandle($Window)
    $tree=[Windows.Automation.TreeScope]::Descendants
    $all=[Windows.Automation.Condition]::TrueCondition
    $tick=[ReviewKeys]::Tick()
    $els=$app.FindAll($tree,$all)
    $boxes=@($els | Where-Object { $_.Current.ClassName -match 'ql-editor' })
    if ($boxes.Count -ne 1 -or $boxes[0].Current.ClassName -notmatch 'ql-blank' -or
        ($els | Where-Object { $_.Current.Name -eq 'プロンプトをコピー' })) { throw 'nonempty chat' }
    $box=$boxes[0]
    $value=$box.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern)
    function Empty-ReviewBox {
        return $box.Current.ClassName -match 'ql-blank' -and $value.Current.Value.Trim() -cin @('','Gemini に相談',"Gemini に相談`nencrypted")
    }
    if (!(Empty-ReviewBox) -or [ReviewKeys]::Tick() -ne $tick) { throw 'draft or user input' }
    $timer=[Diagnostics.Stopwatch]::StartNew()
    $box.SetFocus()
    while (!$box.Current.HasKeyboardFocus -and $timer.ElapsedMilliseconds -lt 800) { Start-Sleep -Milliseconds 25 }
    if (!$box.Current.HasKeyboardFocus -or [ReviewKeys]::GetForegroundWindow() -ne $Window -or
        !(Empty-ReviewBox) -or [ReviewKeys]::Tick() -ne $tick) { throw 'focus changed' }
    if (![ReviewKeys]::Clear($Window,$tick,$true) -or !(Empty-ReviewBox) -or [ReviewKeys]::Tick() -ne $tick) { throw 'unsafe initial state' }
    $value.SetValue($Message)
    do {
        $els=$app.FindAll($tree,$all)
        $send=@($els | Where-Object { $_.Current.Name -eq 'プロンプトを送信' -and $_.Current.IsEnabled })
        if ($send.Count -eq 1 -and $value.Current.Value -ceq $Message) { break }
        Start-Sleep -Milliseconds 40
    } while ($timer.ElapsedMilliseconds -lt 2000)
    $current=@($els | Where-Object { $_.Current.ClassName -match 'ql-editor' })
    $same=$current.Count -eq 1 -and [Windows.Automation.Automation]::Compare($current[0],$box)
    if (!(Test-ReviewReady $box.Current.HasKeyboardFocus ([ReviewKeys]::GetForegroundWindow() -eq $Window) ([ReviewKeys]::Tick() -eq $tick) $same ($value.Current.Value -ceq $Message) ($send.Count -eq 1) ([ReviewKeys]::Clear($Window,$tick,$true)))) { throw 'not sent; check draft' }
    if ($value.Current.Value -cne $Message -or !$box.Current.HasKeyboardFocus -or
        [ReviewKeys]::Tick() -ne $tick -or [ReviewKeys]::GetForegroundWindow() -ne $Window) { throw 'input changed' }
    [Windows.Forms.SendKeys]::SendWait('{ENTER}')
    $elapsed=$timer.ElapsedMilliseconds
    while ($timer.ElapsedMilliseconds -lt 4000) {
        if ($box.Current.ClassName -match 'ql-blank') {
            $els=$app.FindAll($tree,$all)
            if (($els | Where-Object { $_.Current.Name -ceq $Message }) -and
                @($els | Where-Object { $_.Current.Name -eq 'プロンプトをコピー' }).Count -eq 1) {
                return @{ EnterMilliseconds=$elapsed; ConfirmedMilliseconds=$timer.ElapsedMilliseconds }
            }
        }
        Start-Sleep -Milliseconds 70
    }
    throw 'delivery uncertain; do not resend'
}
