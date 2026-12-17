# Pulse MCP Server Adapter Installer (Windows)
#
# Detects the local architecture, downloads the matching pulse-mcp.exe
# from the latest GitHub Release, verifies the signed checksum manifest against
# Pulse's pinned release key, verifies SHA256, and places the binary on PATH.
#
# Usage:
#   irm https://github.com/rcourtman/Pulse/releases/latest/download/install-mcp.ps1 | iex
#
# Options (env vars):
#   PULSE_MCP_VERSION   Override the version to install. Default: latest.
#   PULSE_MCP_BIN_DIR   Where to install. Default: $env:LOCALAPPDATA\pulse-mcp.
#   PULSE_MCP_REPO      GitHub repo. Default: rcourtman/Pulse.
#
# After install, configure your MCP client per `cmd/pulse-mcp/README.md`
# in the Pulse repository (or your installed Pulse server's `docs/AGENT_SUBSTRATE.md`).

param (
    [string]$Version = $env:PULSE_MCP_VERSION,
    [string]$BinDir = $env:PULSE_MCP_BIN_DIR,
    [string]$Repo = $env:PULSE_MCP_REPO
)

$ErrorActionPreference = 'Stop'

if (-not $Version) { $Version = 'latest' }
if (-not $Repo) { $Repo = 'rcourtman/Pulse' }
if (-not $BinDir) { $BinDir = Join-Path $env:LOCALAPPDATA 'pulse-mcp' }
$SignatureIdentity = 'pulse-installer'
$SignatureNamespace = 'pulse-install'
$PinnedReleaseSshPublicKey = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZd/DaH+BldzOkq1A8KVTcFk73nAyrE8aJOyf7i00jm pulse-installer'

function Write-Log($message) {
    Write-Host "[install-mcp] $message"
}

function Resolve-Architecture {
    $arch = $env:PROCESSOR_ARCHITECTURE
    switch ($arch) {
        'AMD64'  { return 'amd64' }
        'ARM64'  { return 'arm64' }
        'X86'    { return '386' }
        default {
            throw "Unsupported architecture: $arch. Build from source: go install github.com/rcourtman/pulse-go-rewrite/cmd/pulse-mcp@latest"
        }
    }
}

function Resolve-ReleaseBase {
    if ($Version -eq 'latest') {
        return "https://github.com/$Repo/releases/latest/download"
    }
    return "https://github.com/$Repo/releases/download/$Version"
}

function Initialize-SshSigVerifier {
    if ("PulseSshSigVerifier" -as [type]) {
        return
    }
    $verifierSource = @'
    using System;
    using System.Globalization;
    using System.IO;
    using System.Numerics;
    using System.Security.Cryptography;
    using System.Text;

    public static class PulseSshSigVerifier {
        private const int MaxArmoredSignatureChars = 16384;
        private static readonly byte[] MagicBytes = Encoding.ASCII.GetBytes("SSHSIG");
        private static readonly BigInteger P = (BigInteger.One << 255) - 19;
        private static readonly BigInteger L = (BigInteger.One << 252) + BigInteger.Parse("27742317777372353535851937790883648493", CultureInfo.InvariantCulture);
        private static readonly BigInteger D = Mod(-121665 * ModInv(121666));
        private static readonly BigInteger TwoD = Mod(2 * D);
        private static readonly BigInteger SqrtMinusOne = BigInteger.ModPow(2, (P - 1) >> 2, P);
        private static readonly BigInteger By = Mod(4 * ModInv(5));
        private static readonly BigInteger Bx = BigInteger.Parse("15112221349535400772501151409588531511454012693041857206046113283949847762202", CultureInfo.InvariantCulture);
        private static readonly Point BasePoint = new Point(Bx, By, BigInteger.One, Mod(Bx * By));
        private static readonly Point IdentityPoint = new Point(BigInteger.Zero, BigInteger.One, BigInteger.One, BigInteger.Zero);

        private sealed class Point {
            public readonly BigInteger X;
            public readonly BigInteger Y;
            public readonly BigInteger Z;
            public readonly BigInteger T;

            public Point(BigInteger x, BigInteger y, BigInteger z, BigInteger t) {
                X = x;
                Y = y;
                Z = z;
                T = t;
            }
        }

        public static void VerifyFile(string filePath, string armoredSignature, string pinnedPublicKey, string expectedNamespace) {
            if (string.IsNullOrEmpty(filePath) || !File.Exists(filePath)) {
                throw new InvalidOperationException("Signed file not found.");
            }
            if (string.IsNullOrWhiteSpace(armoredSignature) || armoredSignature.Length > MaxArmoredSignatureChars) {
                throw new InvalidOperationException("SSH signature payload is missing or exceeds maximum size.");
            }
            if (string.IsNullOrWhiteSpace(pinnedPublicKey)) {
                throw new InvalidOperationException("Pinned SSH public key is missing.");
            }
            if (string.IsNullOrEmpty(expectedNamespace)) {
                throw new InvalidOperationException("Expected SSH signature namespace is missing.");
            }

            byte[] pinnedKeyBlob;
            byte[] pinnedEd25519Key = ParsePinnedEd25519PublicKey(pinnedPublicKey, out pinnedKeyBlob);

            byte[] sigBlob = DecodeArmoredSshSig(armoredSignature);
            if (sigBlob.Length < 6) {
                throw new InvalidOperationException("SSH signature blob is truncated.");
            }
            for (int i = 0; i < 6; i++) {
                if (sigBlob[i] != MagicBytes[i]) {
                    throw new InvalidOperationException("Invalid SSHSIG magic header.");
                }
            }

            int offset = 6;
            uint version = ReadUInt32(sigBlob, ref offset);
            if (version != 1) {
                throw new InvalidOperationException("Unsupported SSHSIG version.");
            }

            byte[] sigPubKeyBlob = ReadSshBytes(sigBlob, ref offset);
            if (!ConstantTimeEquals(sigPubKeyBlob, pinnedKeyBlob)) {
                throw new InvalidOperationException("SSH signature public key does not match pinned release key.");
            }

            string sigNamespace = ReadSshUtf8String(sigBlob, ref offset);
            if (!string.Equals(sigNamespace, expectedNamespace, StringComparison.Ordinal)) {
                throw new InvalidOperationException("SSH signature namespace does not match expected namespace.");
            }

            byte[] reserved = ReadSshBytes(sigBlob, ref offset);
            string hashAlgorithm = ReadSshUtf8String(sigBlob, ref offset);
            if (!string.Equals(hashAlgorithm, "sha512", StringComparison.Ordinal) &&
                !string.Equals(hashAlgorithm, "sha256", StringComparison.Ordinal)) {
                throw new InvalidOperationException("Unsupported SSHSIG hash algorithm: " + hashAlgorithm);
            }

            byte[] innerSigBlob = ReadSshBytes(sigBlob, ref offset);
            if (offset != sigBlob.Length) {
                throw new InvalidOperationException("Trailing data in SSHSIG blob.");
            }

            int innerOffset = 0;
            string innerSigType = ReadSshUtf8String(innerSigBlob, ref innerOffset);
            if (!string.Equals(innerSigType, "ssh-ed25519", StringComparison.Ordinal)) {
                throw new InvalidOperationException("Unsupported SSHSIG signature type: " + innerSigType);
            }
            byte[] rawSignature = ReadSshBytes(innerSigBlob, ref innerOffset);
            if (innerOffset != innerSigBlob.Length || rawSignature.Length != 64) {
                throw new InvalidOperationException("Invalid Ed25519 signature length.");
            }

            byte[] messageHash = ComputeFileHash(filePath, hashAlgorithm);
            byte[] signedData = BuildSignedData(sigNamespace, reserved, hashAlgorithm, messageHash);

            if (!VerifyEd25519(pinnedEd25519Key, signedData, rawSignature)) {
                throw new InvalidOperationException("Ed25519 signature verification failed.");
            }
        }

        private static byte[] ParsePinnedEd25519PublicKey(string pinnedPublicKey, out byte[] wireBlob) {
            string[] parts = pinnedPublicKey.Trim().Split(new char[] { ' ', '\t', '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
            if (parts.Length < 2 || !string.Equals(parts[0], "ssh-ed25519", StringComparison.Ordinal)) {
                throw new InvalidOperationException("Pinned SSH key must be an ssh-ed25519 public key.");
            }
            try {
                wireBlob = Convert.FromBase64String(parts[1]);
            } catch (FormatException) {
                throw new InvalidOperationException("Pinned SSH public key has invalid base64 encoding.");
            }
            int offset = 0;
            string keyType = ReadSshUtf8String(wireBlob, ref offset);
            if (!string.Equals(keyType, "ssh-ed25519", StringComparison.Ordinal)) {
                throw new InvalidOperationException("Pinned SSH key blob type mismatch.");
            }
            byte[] keyBytes = ReadSshBytes(wireBlob, ref offset);
            if (offset != wireBlob.Length || keyBytes.Length != 32) {
                throw new InvalidOperationException("Invalid ssh-ed25519 public key blob.");
            }
            return keyBytes;
        }

        private static byte[] DecodeArmoredSshSig(string armored) {
            string[] rawLines = armored.Split('\n');
            int start = -1;
            int end = -1;
            for (int i = 0; i < rawLines.Length; i++) {
                string line = rawLines[i].TrimEnd('\r');
                if (line.Length == 0 && start < 0) {
                    continue;
                }
                if (start < 0) {
                    if (!string.Equals(line, "-----BEGIN SSH SIGNATURE-----", StringComparison.Ordinal)) {
                        throw new InvalidOperationException("Missing SSHSIG armor header.");
                    }
                    start = i + 1;
                    continue;
                }
                if (string.Equals(line, "-----END SSH SIGNATURE-----", StringComparison.Ordinal)) {
                    end = i;
                    for (int j = i + 1; j < rawLines.Length; j++) {
                        if (rawLines[j].Trim().Length != 0) {
                            throw new InvalidOperationException("Unexpected trailing text after SSHSIG armor footer.");
                        }
                    }
                    break;
                }
            }
            if (start < 0 || end <= start) {
                throw new InvalidOperationException("Malformed SSHSIG armor block.");
            }
            StringBuilder b64 = new StringBuilder();
            for (int i = start; i < end; i++) {
                b64.Append(rawLines[i].Trim());
            }
            if (b64.Length == 0) {
                throw new InvalidOperationException("Empty SSHSIG armor payload.");
            }
            try {
                return Convert.FromBase64String(b64.ToString());
            } catch (FormatException) {
                throw new InvalidOperationException("Invalid base64 in SSHSIG armor payload.");
            }
        }

        private static byte[] ComputeFileHash(string filePath, string hashAlgorithm) {
            using (HashAlgorithm hasher = string.Equals(hashAlgorithm, "sha512", StringComparison.Ordinal)
                ? (HashAlgorithm)SHA512.Create()
                : (HashAlgorithm)SHA256.Create())
            using (FileStream fs = File.OpenRead(filePath)) {
                return hasher.ComputeHash(fs);
            }
        }

        private static byte[] BuildSignedData(string sigNamespace, byte[] reserved, string hashAlgorithm, byte[] messageHash) {
            using (MemoryStream ms = new MemoryStream()) {
                ms.Write(MagicBytes, 0, MagicBytes.Length);
                WriteSshBytes(ms, Encoding.UTF8.GetBytes(sigNamespace));
                WriteSshBytes(ms, reserved);
                WriteSshBytes(ms, Encoding.ASCII.GetBytes(hashAlgorithm));
                WriteSshBytes(ms, messageHash);
                return ms.ToArray();
            }
        }

        private static void WriteSshBytes(Stream s, byte[] data) {
            uint len = (uint)data.Length;
            s.WriteByte((byte)((len >> 24) & 0xFF));
            s.WriteByte((byte)((len >> 16) & 0xFF));
            s.WriteByte((byte)((len >> 8) & 0xFF));
            s.WriteByte((byte)(len & 0xFF));
            if (data.Length > 0) {
                s.Write(data, 0, data.Length);
            }
        }

        private static uint ReadUInt32(byte[] buf, ref int offset) {
            if (offset < 0 || offset > buf.Length - 4) {
                throw new InvalidOperationException("Unexpected end of SSH wire data.");
            }
            uint val = ((uint)buf[offset] << 24)
                | ((uint)buf[offset + 1] << 16)
                | ((uint)buf[offset + 2] << 8)
                | (uint)buf[offset + 3];
            offset += 4;
            return val;
        }

        private static byte[] ReadSshBytes(byte[] buf, ref int offset) {
            uint ulen = ReadUInt32(buf, ref offset);
            if (ulen > (uint)(buf.Length - offset)) {
                throw new InvalidOperationException("SSH wire length exceeds remaining bytes.");
            }
            int len = (int)ulen;
            byte[] slice = new byte[len];
            if (len > 0) {
                Buffer.BlockCopy(buf, offset, slice, 0, len);
                offset += len;
            }
            return slice;
        }

        private static string ReadSshUtf8String(byte[] buf, ref int offset) {
            byte[] raw = ReadSshBytes(buf, ref offset);
            return Encoding.UTF8.GetString(raw);
        }

        private static bool ConstantTimeEquals(byte[] a, byte[] b) {
            if (a == null || b == null || a.Length != b.Length) {
                return false;
            }
            int diff = 0;
            for (int i = 0; i < a.Length; i++) {
                diff |= a[i] ^ b[i];
            }
            return diff == 0;
        }

        private static BigInteger Mod(BigInteger x) {
            BigInteger r = x % P;
            return r.Sign < 0 ? r + P : r;
        }

        private static BigInteger ModInv(BigInteger x) {
            return BigInteger.ModPow(Mod(x), P - 2, P);
        }

        private static BigInteger LittleEndianUnsignedToBigInt(byte[] data, int offset, int count) {
            byte[] padded = new byte[count + 1];
            Buffer.BlockCopy(data, offset, padded, 0, count);
            padded[count] = 0;
            return new BigInteger(padded);
        }

        private static Point DecodePoint(byte[] enc, int offset) {
            byte[] yBytes = new byte[32];
            Buffer.BlockCopy(enc, offset, yBytes, 0, 32);
            int xSign = (yBytes[31] >> 7) & 1;
            yBytes[31] &= 0x7F;
            BigInteger y = LittleEndianUnsignedToBigInt(yBytes, 0, 32);
            if (y >= P) {
                return null;
            }
            BigInteger y2 = Mod(y * y);
            BigInteger u = Mod(y2 - 1);
            BigInteger v = Mod(D * y2 + 1);
            BigInteger v3 = Mod(Mod(v * v) * v);
            BigInteger v7 = Mod(Mod(v3 * v3) * v);
            BigInteger x = Mod(Mod(u * v3) * BigInteger.ModPow(Mod(u * v7), (P - 5) >> 3, P));
            BigInteger vx2 = Mod(v * Mod(x * x));
            if (vx2 == u) {
                // square root matched
            } else if (vx2 == Mod(-u)) {
                x = Mod(x * SqrtMinusOne);
            } else {
                return null;
            }
            if (x.IsZero && xSign == 1) {
                return null;
            }
            int xParity = x.IsEven ? 0 : 1;
            if (xParity != xSign) {
                x = P - x;
            }
            return new Point(x, y, BigInteger.One, Mod(x * y));
        }

        private static Point PointAdd(Point p1, Point p2) {
            BigInteger a = Mod((p1.Y - p1.X) * (p2.Y - p2.X));
            BigInteger b = Mod((p1.Y + p1.X) * (p2.Y + p2.X));
            BigInteger c = Mod(Mod(p1.T * TwoD) * p2.T);
            BigInteger d = Mod(Mod(p1.Z * 2) * p2.Z);
            BigInteger e = Mod(b - a);
            BigInteger f = Mod(d - c);
            BigInteger g = Mod(d + c);
            BigInteger h = Mod(b + a);
            return new Point(Mod(e * f), Mod(g * h), Mod(f * g), Mod(e * h));
        }

        private static Point ScalarMult(Point p, BigInteger scalar) {
            Point result = IdentityPoint;
            Point addend = p;
            BigInteger k = scalar;
            while (k.Sign > 0) {
                if (!k.IsEven) {
                    result = PointAdd(result, addend);
                }
                addend = PointAdd(addend, addend);
                k >>= 1;
            }
            return result;
        }

        private static bool PointsEqual(Point p1, Point p2) {
            if (!Mod(p1.X * p2.Z - p2.X * p1.Z).IsZero) {
                return false;
            }
            return Mod(p1.Y * p2.Z - p2.Y * p1.Z).IsZero;
        }

        private static bool VerifyEd25519(byte[] pubKey, byte[] message, byte[] signature) {
            if (pubKey == null || pubKey.Length != 32 || signature == null || signature.Length != 64) {
                return false;
            }
            BigInteger s = LittleEndianUnsignedToBigInt(signature, 32, 32);
            if (s.Sign < 0 || s >= L) {
                return false;
            }
            Point aPoint = DecodePoint(pubKey, 0);
            if (aPoint == null) {
                return false;
            }
            Point rPoint = DecodePoint(signature, 0);
            if (rPoint == null) {
                return false;
            }

            byte[] hDigest;
            using (SHA512 sha = SHA512.Create()) {
                byte[] hashInput = new byte[64 + message.Length];
                Buffer.BlockCopy(signature, 0, hashInput, 0, 32);
                Buffer.BlockCopy(pubKey, 0, hashInput, 32, 32);
                Buffer.BlockCopy(message, 0, hashInput, 64, message.Length);
                hDigest = sha.ComputeHash(hashInput);
            }
            BigInteger k = LittleEndianUnsignedToBigInt(hDigest, 0, 64) % L;
            Point lhs = ScalarMult(BasePoint, s);
            Point rhs = PointAdd(rPoint, ScalarMult(aPoint, k));
            return PointsEqual(lhs, rhs);
        }
    }
'@
    if ($PSVersionTable.PSEdition -eq "Core") {
        $refs = @(
            [System.Numerics.BigInteger].Assembly.Location,
            [System.Security.Cryptography.HashAlgorithm].Assembly.Location,
            [System.Security.Cryptography.SHA512].Assembly.Location
        ) | Select-Object -Unique
        Add-Type -TypeDefinition $verifierSource -ReferencedAssemblies $refs
    } else {
        Add-Type -TypeDefinition $verifierSource -ReferencedAssemblies @("System.Numerics")
    }
}

function Assert-ChecksumManifestSignature($manifestPath, $signaturePath) {
    # Verify the SSHSIG (ssh-ed25519) signature natively in .NET instead of
    # piping checksums.txt into Win32-OpenSSH ssh-keygen.exe -Y verify, which
    # hangs inside sshsig_verify_fd on payloads larger than 8 KiB.
    Initialize-SshSigVerifier
    try {
        $armoredSignature = [System.IO.File]::ReadAllText($signaturePath, [System.Text.Encoding]::UTF8)
        [PulseSshSigVerifier]::VerifyFile($manifestPath, $armoredSignature, $PinnedReleaseSshPublicKey, $SignatureNamespace)
    } catch {
        throw 'cryptographic signature verification failed for checksums.txt'
    }
}

function Get-VerifiedRemoteChecksum($base, $binaryName) {
    $checksumsUrl = "$base/checksums.txt"
    $signatureUrl = "$checksumsUrl.sshsig"
    $manifestPath = [System.IO.Path]::GetTempFileName()
    $signaturePath = [System.IO.Path]::GetTempFileName()
    try {
        try {
            Invoke-WebRequest -Uri $checksumsUrl -UseBasicParsing -OutFile $manifestPath -ErrorAction Stop
        } catch {
            throw 'could not fetch checksums.txt; refusing unverified install'
        }
        try {
            Invoke-WebRequest -Uri $signatureUrl -UseBasicParsing -OutFile $signaturePath -ErrorAction Stop
        } catch {
            throw 'could not fetch checksums.txt.sshsig; refusing unverified install'
        }
        Assert-ChecksumManifestSignature $manifestPath $signaturePath
        Write-Log 'release signature verified'

        $matches = @()
        foreach ($line in [System.IO.File]::ReadAllLines($manifestPath)) {
            $parts = $line.Trim() -split '\s+', 2
            if ($parts.Length -eq 2 -and $parts[1] -ceq $binaryName) {
                $matches += $parts[0]
            }
        }
        if ($matches.Count -ne 1 -or $matches[0] -notmatch '^[0-9a-fA-F]{64}$') {
            throw "checksums.txt must contain exactly one valid SHA256 entry for $binaryName"
        }
        return $matches[0].ToLowerInvariant()
    } finally {
        Remove-Item -Force $manifestPath, $signaturePath -ErrorAction SilentlyContinue
    }
}

function Main {
    $arch = Resolve-Architecture
    $platform = "windows-$arch"
    $binaryName = "pulse-mcp-$platform.exe"
    $base = Resolve-ReleaseBase
    $url = "$base/$binaryName"

    Write-Log "platform: $platform"
    Write-Log "install dir: $BinDir"
    Write-Log "downloading: $url"

    if (-not (Test-Path $BinDir)) {
        New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
    }

    $tmp = [System.IO.Path]::GetTempFileName()
    try {
        try {
            Invoke-WebRequest -Uri $url -UseBasicParsing -OutFile $tmp -ErrorAction Stop
        } catch {
            throw "download failed: $url`nIf a release exists for this version, the binary may not yet be published for $platform.`nBuild from source: go install github.com/rcourtman/pulse-go-rewrite/cmd/pulse-mcp@latest"
        }

        $expected = Get-VerifiedRemoteChecksum $base $binaryName
        $actual = (Get-FileHash -Path $tmp -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actual -ne $expected) {
            throw "sha256 mismatch for ${binaryName}: expected $expected, got $actual"
        }
        Write-Log 'sha256 verified'

        $dest = Join-Path $BinDir 'pulse-mcp.exe'
        Move-Item -Path $tmp -Destination $dest -Force
        Write-Log "installed: $dest"
    } finally {
        if (Test-Path $tmp) { Remove-Item -Force $tmp -ErrorAction SilentlyContinue }
    }

    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    if (-not ($userPath -split ';' | Where-Object { $_ -eq $BinDir })) {
        Write-Log "note: $BinDir is not on your user PATH. To add it, run:"
        Write-Log "  [Environment]::SetEnvironmentVariable('Path', `"`$BinDir;`$env:Path`", 'User')"
    }

    Write-Log ''
    Write-Log 'next steps:'
    Write-Log '  1. Mint a Pulse API token in Settings -> API Access (with monitoring:read,'
    Write-Log '     and monitoring:write if you want the operator-state write tools).'
    Write-Log '  2. Wire pulse-mcp into your MCP client per the cmd/pulse-mcp/README.md'
    Write-Log '     in the Pulse repository (or docs/AGENT_SUBSTRATE.md in your Pulse install).'
}

Main
