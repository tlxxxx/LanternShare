# Rebuild the app's own vector mark at all launcher sizes on Windows.
$ErrorActionPreference="Stop"
Add-Type -AssemblyName System.Drawing
$project=Split-Path $PSScriptRoot -Parent
function New-LanternBitmap {
    param([int]$Size)
    $bitmap=[Drawing.Bitmap]::new($Size,$Size,[Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g=[Drawing.Graphics]::FromImage($bitmap)
    $g.SmoothingMode=[Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.PixelOffsetMode=[Drawing.Drawing2D.PixelOffsetMode]::HighQuality
    $g.Clear([Drawing.Color]::Transparent)
    $g.ScaleTransform($Size/128.0,$Size/128.0)
    $path=New-Object Drawing.Drawing2D.GraphicsPath
    $path.AddArc(3,3,60,60,180,90)
    $path.AddArc(65,3,60,60,270,90)
    $path.AddArc(65,65,60,60,0,90)
    $path.AddArc(3,65,60,60,90,90)
    $path.CloseFigure()
    $bounds=[Drawing.RectangleF]::new(0,0,128,128)
    $paint=[Drawing.Drawing2D.LinearGradientBrush]::new($bounds,[Drawing.Color]::FromArgb(0,151,124),[Drawing.Color]::FromArgb(6,64,76),55.0)
    $g.FillPath($paint,$path)
    for($i=0;$i -lt 2;$i++){
        $color=if($i -eq 0){[Drawing.Color]::White}else{[Drawing.Color]::FromArgb(159,255,225)}
        $pen=[Drawing.Pen]::new($color,10.5)
        $pen.StartCap=[Drawing.Drawing2D.LineCap]::Round
        $pen.EndCap=[Drawing.Drawing2D.LineCap]::Round
        $pen.LineJoin=[Drawing.Drawing2D.LineJoin]::Round
        $g.DrawLine($pen,39,46,97,46)
        $g.DrawLines($pen,[Drawing.Point[]]@([Drawing.Point]::new(82,30),[Drawing.Point]::new(98,46),[Drawing.Point]::new(82,62)))
        $pen.Dispose()
        $g.TranslateTransform(128,128)
        $g.RotateTransform(180)
    }
    $paint.Dispose()
    $path.Dispose()
    $g.Dispose()
    return $bitmap
}

$assets=New-Item -ItemType Directory -Path "$project\assets" -Force
$logo=New-LanternBitmap 512
$logo.Save("$assets\mark.png",[Drawing.Imaging.ImageFormat]::Png)
$logo.Dispose()
foreach($entry in @{'mdpi'=48;'hdpi'=72;'xhdpi'=96;'xxhdpi'=144;'xxxhdpi'=192}.GetEnumerator()){
    $folder=New-Item -ItemType Directory -Path "$project\android\app\src\main\res\mipmap-$($entry.Key)" -Force
    $img=New-LanternBitmap $entry.Value
    $img.Save("$folder\ic_launcher.png",[Drawing.Imaging.ImageFormat]::Png)
    $img.Dispose()
}
$sizes=@(16,20,24,32,40,48,64,96,128,256)
$icons=@()
$writer=[IO.BinaryWriter]::new([IO.File]::Create("$project\windows\runner\resources\app_icon.ico"))
try{
    $writer.Write([UInt16]0)
    $writer.Write([UInt16]1)
    $writer.Write([UInt16]$sizes.Count)
    $offset=6+16*$sizes.Count
    foreach($s in $sizes){
        $img=New-LanternBitmap $s
        $ms=[IO.MemoryStream]::new()
        $img.Save($ms,[Drawing.Imaging.ImageFormat]::Png)
        $img.Dispose()
        $buffer=$ms.ToArray()
        $ms.Dispose()
        $icons+=,($buffer)
        $writer.Write([Byte]($s%256))
        $writer.Write([Byte]($s%256))
        $writer.Write([UInt16]0)
        $writer.Write([UInt16]1)
        $writer.Write([UInt16]32)
        $writer.Write([UInt32]$buffer.Length)
        $writer.Write([UInt32]$offset)
        $offset+=$buffer.Length
    }
    foreach($raw in $icons){$writer.Write([Byte[]]$raw)}
}finally{$writer.Dispose()}
