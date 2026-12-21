$s=[Console]::In.ReadToEnd().ToCharArray()
for($i=0; $i -lt $s.Length; $i++){
    $x=[int]$s[$i]
    $s[$i]=if(!($x -band 1)){'0'}elseif(!($x -band 2)){'1'}elseif($x -band 4){'2'}else{'0'}
}
[Console]::Write($s)
