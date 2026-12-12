param([ValidateSet('status','enable','disable')][string]$Operation, [string]$PackagePath, [string]$ExpectedSid)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$packageName = 'FreeView.ImageConversion'
$publisher = 'CN=FreeView, OID.2.25.311729368913984317654407730594956997722=1'
try {
    # UAC with another account must not install the feature for the wrong user.
    if ($ExpectedSid -and [Security.Principal.WindowsIdentity]::GetCurrent().User.Value -ne $ExpectedSid) {
        throw [UnauthorizedAccessException]::new('Use the same Windows account to enable image conversion')
    }
    $packages = @(Get-AppxPackage -Name $packageName | Where-Object Publisher -eq $publisher)
    if ($Operation -eq 'status') {
        $ready = $packages.Count -eq 1 -and $packages[0].Status -eq 'Ok'
        if ($ready) {
            foreach ($file in @('FreeViewConvert.exe','FreeViewConvertShell.dll')) {
                $ready = $ready -and (Test-Path -LiteralPath (Join-Path $packages[0].InstallLocation $file) -PathType Leaf)
            }
        }
        [pscustomobject]@{Installed=($packages.Count -gt 0); Ready=$ready; Version=([string]$packages[0].Version)} | ConvertTo-Json -Compress
    } elseif ($Operation -eq 'enable') {
        # Unsigned packages are confined to local test installers. This does not
        # import a certificate, enable Developer Mode, or register a legacy verb.
        # An update replaces files the menu's COM surrogate may still hold;
        # ForceApplicationShutdown stops only this package's own processes,
        # never Explorer, which hosts the menu out of process.
        Add-AppxPackage -Path $PackagePath -AllowUnsigned -ForceUpdateFromAnyVersion -ForceApplicationShutdown -ErrorAction Stop
    } else {
        foreach ($package in $packages) {
            Remove-AppxPackage -Package $package.PackageFullName -ErrorAction Stop
        }
    }
    exit 0
} catch {
    [Console]::Error.WriteLine($_.Exception.Message)
    exit $_.Exception.HResult
}
