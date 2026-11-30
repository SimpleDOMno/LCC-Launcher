[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Name,
    [string]$SshPath = 'ssh'
)

$ErrorActionPreference = 'Stop'
if ($Name -notmatch '^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$') {
    throw 'Friend name must be 1-32 letters, digits, underscores or hyphens, and start with a letter or digit.'
}

$key = [Convert]::ToHexString([System.Security.Cryptography.RandomNumberGenerator]::GetBytes(32)).ToLowerInvariant()
$payload = @{ key = $key; name = $Name } | ConvertTo-Json -Compress
$remoteCode = 'import json,os,pathlib,sys,tempfile; d=json.load(sys.stdin); p=pathlib.Path.home()/"updates"/"friend-keys.json"; p.parent.mkdir(parents=True,exist_ok=True); data=json.loads(p.read_text(encoding="utf-8")) if p.exists() else {}; assert isinstance(data,dict); assert d["key"] not in data; data[d["key"]]=d["name"]; fd,tmp=tempfile.mkstemp(prefix=".friend-keys-",dir=str(p.parent)); f=os.fdopen(fd,"w",encoding="utf-8"); json.dump(data,f,indent=2); f.write("\n"); f.flush(); os.fsync(f.fileno()); f.close(); os.replace(tmp,p); print("KEY_ADDED")'
$startInfo = [System.Diagnostics.ProcessStartInfo]::new()
$startInfo.FileName = $SshPath
$startInfo.UseShellExecute = $false
$startInfo.RedirectStandardInput = $true
$startInfo.RedirectStandardOutput = $true
$startInfo.RedirectStandardError = $true
$startInfo.ArgumentList.Add('update-server')
$startInfo.ArgumentList.Add("python3 -c '$remoteCode'")
$process = [System.Diagnostics.Process]::new()
$process.StartInfo = $startInfo
if (-not $process.Start()) { throw 'Could not start ssh. Check that OpenSSH is installed and the update-server alias works.' }
$stdoutTask = $process.StandardOutput.ReadToEndAsync()
$stderrTask = $process.StandardError.ReadToEndAsync()
$process.StandardInput.WriteLine($payload)
$process.StandardInput.Close()
$process.WaitForExit()
$stdout = $stdoutTask.GetAwaiter().GetResult().Trim()
$null = $stderrTask.GetAwaiter().GetResult()
if ($process.ExitCode -ne 0 -or $stdout -notmatch '(^|\r?\n)KEY_ADDED($|\r?\n)') {
    throw 'The key was not added on update-server. Check SSH access and the server key file, then retry.'
}
Write-Output ('friend_key="' + $key + '"')
