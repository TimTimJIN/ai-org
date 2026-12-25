# Run beside the verified offline kit, guard.sh and _chain.sh, with Git for Windows.
$ErrorActionPreference='Stop'
$gitExe=(Get-Command git.exe -CommandType Application|Select-Object -First 1).Source
. "$PSScriptRoot\verify.ps1"
$repo="$td\git fixture"
$hooks="$stub\githooks"
$policy="$td\policy.json"
$marker="$repo\seen"
$utf8=[Text.UTF8Encoding]::new($false)
$null=New-Item -ItemType Directory $repo,$hooks
[IO.File]::WriteAllText($policy,(@{dev_roots=@($repo);data=$data}|ConvertTo-Json),$utf8)
[IO.File]::WriteAllText("$repo\STATUS.md","fixture",$utf8)
function Invoke-LocalFixture($file,$arguments,$owned=$false,$deny=$false){
 $si=[Diagnostics.ProcessStartInfo]::new($file,$arguments)
 $si.WorkingDirectory=$repo
 $si.UseShellExecute=$false
 $si.CreateNoWindow=$true
 $si.RedirectStandardInput=$true
 $si.RedirectStandardOutput=$true
 $si.RedirectStandardError=$true
 $si.EnvironmentVariables.Clear()
 foreach($key in 'HOME','TEMP','TMP','USERPROFILE','LOCALAPPDATA'){$si.EnvironmentVariables[$key]=$td}
 $si.EnvironmentVariables['SYSTEMROOT']=$env:SystemRoot
 $si.EnvironmentVariables['PATH']="$(Split-Path $gitExe);$env:SystemRoot\System32"
 $si.EnvironmentVariables['GIT_CONFIG_NOSYSTEM']='1'
 $si.EnvironmentVariables['GIT_CONFIG_GLOBAL']="$td\empty.gitconfig"
 $si.EnvironmentVariables['AI_ORG_CONFIG']=$policy
 $si.EnvironmentVariables['AI_ORG_DATA']=$data
 if($owned){$si.EnvironmentVariables['AI_ORG_TOKEN_FILE']=$receipt}
 $proc=[Diagnostics.Process]::Start($si)
 try{
  $proc.StandardInput.Close()
  $out=$proc.StandardOutput.ReadToEndAsync()
  $err=$proc.StandardError.ReadToEndAsync()
  $proc.WaitForExit()
  if($deny){
   if(!$proc.ExitCode -or ($err.Result+$out.Result) -notmatch '\[ai-org\]'){throw "not a guard refusal: $step"}
  }elseif($proc.ExitCode){throw "failed: $step ($($proc.ExitCode))"}
 }finally{$proc.Dispose()}
}
$step='init'
Invoke-LocalFixture $gitExe 'init -q'
Invoke-LocalFixture $gitExe ('config --local core.hooksPath "'+$hooks.Replace('\','/')+'"')
$names='pre-commit','prepare-commit-msg','pre-merge-commit','pre-applypatch','pre-push'
foreach($name in $names){
 Copy-Item "$PSScriptRoot\guard.sh" "$hooks\$name"
 [IO.File]::WriteAllText("$repo\.git\hooks\$name",("#!/bin/sh"+[char]10+"echo $name >> seen"+[char]10),$utf8)
}
function Test-LocalGuards($phase,$owned,$deny){
 foreach($name in $names){
  $step="$phase $name"
  Invoke-LocalFixture $gitExe "hook run $name -- fixture local" $owned $deny
  if(!$deny){$expected.Add($name)}
  $actual=if(Test-Path -LiteralPath $marker){[IO.File]::ReadAllLines($marker)}
  if(($actual -join ',') -cne ($expected -join ',')){throw "wrong chain: $step"}
 }
}
$expected=[Collections.Generic.List[string]]::new()
$registered=$false
foreach($j in 0,1,0){
 $v="$install\v0.3.0-rc.$(13+$j)"
 $chain="$v\extensions\dev\githooks\_chain.sh"
 if(!(Test-Path -LiteralPath $chain)){Copy-Item "$PSScriptRoot\_chain.sh" $chain}
 [IO.File]::WriteAllText($pointer,$v,$utf8)
 $child="$v\native\ai-org.exe"
 Test-LocalGuards 'before' $false $true
 $step='start'
 Invoke-GuardFixture $child ('start --case '+$id+' --agent "Codex fixture" --token-file "'+$receipt+'"') '' 0
 try{
  if(!$registered){
   $step='register'
   Invoke-LocalFixture $child "dev register --case $id --status-file STATUS.md" $true
   $registered=$true
  }
  Test-LocalGuards 'missing' $false $true
  Test-LocalGuards 'owned' $true $false
 }finally{
  $step='finish'
  Invoke-GuardFixture $child ('finish --case '+$id+' --token-file "'+$receipt+'" --status-unchanged') '' 0
 }
 Test-LocalGuards 'released' $true $true
 if((Test-Path -LiteralPath $receipt) -or $before.Hash -ne (Get-FileHash $task).Hash){throw 'git fixture cleanup'}
}
'isolated Git: 15 chained, 45 denied, 3 start and finish pairs'
