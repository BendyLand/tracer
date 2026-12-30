from app.models.user import User
from app import util

def run():
    u = User("x")
    print(util.slugify("y"))
