"""Crops a picture to its content, keeping a 44-pixel margin of the page colour.

Usage: crop.py PICTURE.png CROPPED.png
"""
import sys
from PIL import Image, ImageChops
im = Image.open(sys.argv[1]).convert('RGB')
bg = Image.new('RGB', im.size, (13, 16, 22))
box = ImageChops.difference(im, bg).point(lambda v: 255 if v > 3 else 0).getbbox()
m = 44
box = (max(box[0] - m, 0), max(box[1] - m, 0), min(box[2] + m, im.width), min(box[3] + m, im.height))
im.crop(box).save(sys.argv[2], optimize=True)
